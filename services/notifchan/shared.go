package notifchan

import (
	"context"
	"strconv"

	"github.com/hashicorp/terraform-plugin-framework-validators/int64validator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-framework/types/basetypes"

	"github.com/uptrace/terraform/api"
	"github.com/uptrace/terraform/tfutil"
)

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

// channelModel holds the attributes common to every channel resource
// (sharedAttributes). Each model embeds it, by value: the framework refuses an
// embedded pointer.
type channelModel struct {
	ID        types.String `tfsdk:"id"`
	ProjectID types.String `tfsdk:"project_id"`
	Name      types.String `tfsdk:"name"`
	Status    types.String `tfsdk:"status"`
	RateLimit types.Object `tfsdk:"rate_limit"`
}

// channel returns the shared attributes of the model that embeds m.
func (m *channelModel) channel() *channelModel { return m }

// imported reports whether m is the state of an import, which knows the IDs
// alone, before a read fills it.
func (m *channelModel) imported() bool { return m.Name.IsNull() }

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
	}
}

// applyShared writes the channel fields common to every type from ch into m.
func applyShared(ctx context.Context, ch *channelResponse, m *channelModel) diag.Diagnostics {
	m.ID = types.StringValue(strconv.FormatUint(ch.ID, 10))
	m.Name = types.StringValue(ch.Name)
	m.Status = types.StringValue(string(ch.Status))
	return applyRateLimit(ctx, ch.RateLimit, &m.RateLimit)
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

// importChannel accepts "<project_id>:<channel_id>".
func importChannel(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	tfutil.ImportStateCompoundID(ctx, req, resp,
		tfutil.ImportField{Name: "project_id", Parse: tfutil.ParseUint32},
		tfutil.ImportField{Name: "channel_id", Parse: tfutil.ParseUint64},
	)
}

// channelSchemaVersion is the schema version of every channel resource.
// Version 1 removed the routing attributes, which routing rules took over.
const channelSchemaVersion = 1

// channelStateUpgraders maps each earlier schema version of a channel
// resource to the current one. A version 0 state, stored by v0.4.0 or older,
// loses match_all, condition, priorities and monitor_ids. It keeps
// terraform:TC-2.
func channelStateUpgraders() map[int64]resource.StateUpgrader {
	return map[int64]resource.StateUpgrader{
		0: tfutil.DropAttributes("match_all", "condition", "priorities", "monitor_ids"),
	}
}
