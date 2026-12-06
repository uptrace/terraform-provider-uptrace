package notifchan

import (
	"context"
	"fmt"
	"strconv"

	"github.com/hashicorp/terraform-plugin-framework-validators/int64validator"
	"github.com/hashicorp/terraform-plugin-framework-validators/listvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/setvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-framework/types/basetypes"

	"github.com/uptrace/terraform/api"
	"github.com/uptrace/terraform/tfutil"
)

var channelPriorities = []string{"info", "low", "medium", "high"}

// rateLimitModes are the modes rate_limit states. The default is the absence
// of rate_limit, so that a configuration that omits it brings the channel back
// to the default rather than keeping a limit set elsewhere.
var rateLimitModes = []string{
	string(api.NotificationChannelRateLimitModeCustom),
	string(api.NotificationChannelRateLimitModeOff),
}

// rateLimitModel is the rate_limit block.
type rateLimitModel struct {
	Mode    types.String `tfsdk:"mode"`
	PerHour types.Int64  `tfsdk:"per_hour"`
	Burst   types.Int64  `tfsdk:"burst"`
}

var rateLimitAttrTypes = map[string]attr.Type{
	"mode":     types.StringType,
	"per_hour": types.Int64Type,
	"burst":    types.Int64Type,
}

// sharedAttributes returns the schema attributes common to every typed
// notification-channel resource. Each concrete resource appends its own
// type-specific params attributes.
func sharedAttributes() map[string]schema.Attribute {
	return map[string]schema.Attribute{
		"id": schema.StringAttribute{
			Computed:    true,
			Description: "Channel ID.",
			PlanModifiers: []planmodifier.String{
				stringplanmodifier.UseStateForUnknown(),
			},
		},
		"project_id": schema.StringAttribute{
			Required:    true,
			Description: "Project ID this channel belongs to. Changing this forces recreation.",
			PlanModifiers: []planmodifier.String{
				stringplanmodifier.RequiresReplace(),
			},
		},
		"name": schema.StringAttribute{
			Required:    true,
			Description: "Human-readable channel name.",
		},
		"status": schema.StringAttribute{
			Computed:    true,
			Description: "Channel status (delivering, paused, disabled, draft).",
		},
		"match_all": schema.BoolAttribute{
			Optional:    true,
			Computed:    true,
			Default:     booldefault.StaticBool(true),
			Description: "Match all monitors. If false, only the monitors in monitor_ids, or the monitors that name the channel in their channel_ids, route here.",
		},
		"condition": schema.StringAttribute{
			Optional:    true,
			Description: "Alert condition expression.",
		},
		"rate_limit": schema.SingleNestedAttribute{
			Optional: true,
			Description: "How many notifications the channel delivers. Omit it for the default " +
				"limit: 100 notifications an hour with a burst of 20, or 30 an hour with a burst " +
				"of 10 for an email channel. A notification past the limit is not sent and is " +
				"not retried, except the resolve of an alert in an incident tool.",
			Attributes: map[string]schema.Attribute{
				"mode": schema.StringAttribute{
					Required:    true,
					Description: "custom applies per_hour and burst; off sends every notification.",
					Validators:  []validator.String{stringvalidator.OneOf(rateLimitModes...)},
				},
				"per_hour": schema.Int64Attribute{
					Optional:    true,
					Description: "Notifications an hour, 1 to 100000. Required when mode is custom.",
					Validators:  []validator.Int64{int64validator.Between(1, 100_000)},
				},
				"burst": schema.Int64Attribute{
					Optional: true,
					Description: "Notifications sent at once before the hourly rate applies, " +
						"1 to 10000. Required when mode is custom.",
					Validators: []validator.Int64{int64validator.Between(1, 10_000)},
				},
			},
			Validators: []validator.Object{rateLimitValidator{}},
		},
		"priorities": schema.ListAttribute{
			Required:    true,
			ElementType: types.StringType,
			Description: "Alert priorities to match. Valid values: info, low, medium, high.",
			Validators: []validator.List{
				// OneOf skips a null element, which would be sent as "".
				listvalidator.NoNullValues(),
				listvalidator.ValueStringsAre(stringvalidator.OneOf(channelPriorities...)),
			},
		},
		"monitor_ids": schema.SetAttribute{
			Optional:    true,
			ElementType: types.StringType,
			Description: "Monitor IDs to match when match_all is false. Omit to leave the links alone, as when monitors name the channel in their channel_ids; set [] to detach every monitor.",
			// A null element would reach buildSharedRequest as "", which does not parse.
			Validators: []validator.Set{setvalidator.NoNullValues()},
		},
	}
}

// sharedFields is a pointer bundle each concrete-resource apply uses to write
// shared fields from the API response into its flat model.
type sharedFields struct {
	ID         *types.String
	Name       *types.String
	Status     *types.String
	MatchAll   *types.Bool
	Condition  *types.String
	RateLimit  *types.Object
	Priorities *types.List
	MonitorIDs *types.Set
}

// applyShared writes channel fields common to every type from ch into f.
// Priorities always round-trips; MonitorIDs preserves an explicit empty list.
func applyShared(ctx context.Context, ch *channelResponse, f sharedFields) diag.Diagnostics {
	var diags diag.Diagnostics

	*f.ID = types.StringValue(strconv.FormatUint(ch.ID, 10))
	*f.Name = types.StringValue(ch.Name)
	*f.Status = types.StringValue(string(ch.Status))
	*f.MatchAll = types.BoolValue(ch.MatchAll)

	if ch.Condition != "" {
		*f.Condition = types.StringValue(ch.Condition)
	} else {
		*f.Condition = types.StringNull()
	}

	diags.Append(applyRateLimit(ctx, ch.RateLimit, f.RateLimit)...)

	if len(ch.Priorities) > 0 {
		vals := make([]types.String, len(ch.Priorities))
		for i, p := range ch.Priorities {
			vals[i] = types.StringValue(string(p))
		}
		v, d := types.ListValueFrom(ctx, types.StringType, vals)
		diags.Append(d...)
		*f.Priorities = v
	} else {
		v, d := types.ListValueFrom(ctx, types.StringType, []types.String{})
		diags.Append(d...)
		*f.Priorities = v
	}

	// An unset monitor_ids does not manage the links (see buildSharedRequest),
	// so it stays null whatever links the monitors declared.
	if !f.MonitorIDs.IsNull() {
		vals := make([]types.String, len(ch.MonitorIDs))
		for i, id := range ch.MonitorIDs {
			vals[i] = types.StringValue(strconv.FormatUint(id, 10))
		}
		v, d := types.SetValueFrom(ctx, types.StringType, vals)
		diags.Append(d...)
		*f.MonitorIDs = v
	}

	return diags
}

// buildSharedRequest populates the non-params fields of a channel request
// from the shared pointer bundle. Callers set Type and Params themselves.
func buildSharedRequest(ctx context.Context, f sharedFields, body *channelRequest) diag.Diagnostics {
	var diags diag.Diagnostics

	body.Name = f.Name.ValueString()

	if !f.MatchAll.IsNull() && !f.MatchAll.IsUnknown() {
		v := f.MatchAll.ValueBool()
		body.MatchAll = &v
	}
	// Always sent: the server keeps the stored condition when the key is
	// absent and clears it on an empty string, so a condition removed from
	// the configuration (a null plan) must send the empty string.
	condition := ""
	if !f.Condition.IsNull() && !f.Condition.IsUnknown() {
		condition = f.Condition.ValueString()
	}
	body.Condition = &condition

	rateLimit, d := buildRateLimit(ctx, *f.RateLimit)
	diags.Append(d...)
	if diags.HasError() {
		return diags
	}
	body.RateLimit = rateLimit

	var priorities []types.String
	diags.Append(f.Priorities.ElementsAs(ctx, &priorities, false)...)
	if diags.HasError() {
		return diags
	}
	for _, p := range priorities {
		body.Priorities = append(body.Priorities, api.AlertPriority(p.ValueString()))
	}

	// A channel and a monitor share their links, and either side may declare
	// them. An unset monitor_ids omits the key, which keeps the stored links, so a
	// monitor's channel_ids can own them; a set one replaces them, [] included.
	if !f.MonitorIDs.IsNull() && !f.MonitorIDs.IsUnknown() {
		ids := []uint64{}
		body.MonitorIDs = &ids
		var monitorIDs []types.String
		diags.Append(f.MonitorIDs.ElementsAs(ctx, &monitorIDs, false)...)
		if diags.HasError() {
			return diags
		}
		for _, id := range monitorIDs {
			v, err := strconv.ParseUint(id.ValueString(), 10, 64)
			if err != nil {
				diags.AddAttributeError(
					path.Root("monitor_ids"),
					"invalid monitor_id",
					fmt.Sprintf("expected a decimal integer, got %q: %s", id.ValueString(), err.Error()),
				)
				return diags
			}
			ids = append(ids, v)
		}
	}

	return diags
}

// buildRateLimit converts rate_limit. It is always sent: a null rate_limit is
// the default mode, so removing the block from the configuration brings the
// channel back to the default limit.
func buildRateLimit(
	ctx context.Context, v types.Object,
) (*api.NotificationChannelRateLimit, diag.Diagnostics) {
	if v.IsNull() || v.IsUnknown() {
		return &api.NotificationChannelRateLimit{Mode: api.NotificationChannelRateLimitModeDefault}, nil
	}
	var m rateLimitModel
	diags := v.As(ctx, &m, basetypes.ObjectAsOptions{})
	if diags.HasError() {
		return nil, diags
	}
	return &api.NotificationChannelRateLimit{
		Mode:    api.NotificationChannelRateLimitMode(m.Mode.ValueString()),
		PerHour: int(m.PerHour.ValueInt64()),
		Burst:   int(m.Burst.ValueInt64()),
	}, diags
}

// applyRateLimit writes the served rate limit into dst: null for the default
// mode, which is how a configuration states it.
func applyRateLimit(
	ctx context.Context, rl api.NotificationChannelRateLimit, dst *types.Object,
) diag.Diagnostics {
	if rl.Mode == api.NotificationChannelRateLimitModeDefault || rl.Mode == "" {
		*dst = types.ObjectNull(rateLimitAttrTypes)
		return nil
	}
	m := rateLimitModel{
		Mode:    types.StringValue(string(rl.Mode)),
		PerHour: types.Int64Null(),
		Burst:   types.Int64Null(),
	}
	if rl.PerHour != 0 {
		m.PerHour = types.Int64Value(int64(rl.PerHour))
	}
	if rl.Burst != 0 {
		m.Burst = types.Int64Value(int64(rl.Burst))
	}
	v, diags := types.ObjectValueFrom(ctx, rateLimitAttrTypes, m)
	*dst = v
	return diags
}

// rejectChannelType guards a per-type read mapper against a stale state or
// an out-of-band type change. Returns a diagnostic when the API response
// does not match the expected type.
func rejectChannelType(expected string, ch *channelResponse, diags *diag.Diagnostics) {
	if ch.Type == expected {
		return
	}
	diags.AddError(
		"channel type mismatch",
		"expected notification channel of type "+expected+", but channel id="+strconv.FormatUint(ch.ID, 10)+" is type "+ch.Type+".",
	)
}

// importChannel accepts "<project_id>:<channel_id>". It sets monitor_ids to
// an empty set, so the first read fills in the links the channel has.
func importChannel(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	tfutil.ImportStateCompoundID(ctx, req, resp,
		tfutil.ImportField{Name: "project_id", Parse: tfutil.ParseUint32},
		tfutil.ImportField{Name: "channel_id", Parse: tfutil.ParseUint64},
	)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("monitor_ids"), types.SetValueMust(types.StringType, nil))...)
}
