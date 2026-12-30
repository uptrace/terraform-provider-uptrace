package routingrule

import (
	"cmp"
	"context"
	"fmt"
	"strconv"

	"github.com/hashicorp/terraform-plugin-framework-validators/listvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/setvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/listdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/setdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-framework/types/basetypes"
	"github.com/hashicorp/terraform-plugin-log/tflog"

	"github.com/uptrace/terraform/api"
	"github.com/uptrace/terraform/client"
	"github.com/uptrace/terraform/tfutil"
)

var (
	_ resource.Resource                   = &RoutingRuleResource{}
	_ resource.ResourceWithConfigure      = &RoutingRuleResource{}
	_ resource.ResourceWithImportState    = &RoutingRuleResource{}
	_ resource.ResourceWithModifyPlan     = &RoutingRuleResource{}
	_ resource.ResourceWithValidateConfig = &RoutingRuleResource{}
)

// RoutingRuleResource manages a routing rule: the alerts or the incidents of a
// project it matches, and the channels it delivers them to.
type RoutingRuleResource struct {
	client *client.Client
}

// maxChannels is the server's bound on a routing rule's channels, named as the
// contract names it (the RoutingRuleRequest schema's x-constants).
const maxChannels = 100

func NewRoutingRuleResource() resource.Resource {
	return &RoutingRuleResource{}
}

// routingRuleModel is the state of uptrace_routing_rule. Its attributes spell
// the fields of api.RoutingRule in snake case.
type routingRuleModel struct {
	ID          types.String `tfsdk:"id"`
	ProjectID   types.String `tfsdk:"project_id"`
	Name        types.String `tfsdk:"name"`
	Subject     types.String `tfsdk:"subject"`
	AllMonitors types.Bool   `tfsdk:"all_monitors"`
	MonitorIDs  types.Set    `tfsdk:"monitor_ids"`
	Matchers    types.List   `tfsdk:"matchers"`
	ChannelIDs  types.Set    `tfsdk:"channel_ids"`
	Expression  types.String `tfsdk:"expression"`
}

// matcherModel is one element of matchers.
type matcherModel struct {
	Key   types.String `tfsdk:"key"`
	Op    types.String `tfsdk:"op"`
	Value types.List   `tfsdk:"value"`
}

var (
	matcherAttrTypes = map[string]attr.Type{
		"key":   types.StringType,
		"op":    types.StringType,
		"value": types.ListType{ElemType: types.StringType},
	}
)

func (r *RoutingRuleResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_routing_rule"
}

func (r *RoutingRuleResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	ops := make([]string, 0, len(api.AlertMatchOpValues()))
	for _, op := range api.AlertMatchOpValues() {
		ops = append(ops, string(op))
	}
	subjects := make([]string, 0, len(api.RoutingRuleSubjectValues()))
	for _, subject := range api.RoutingRuleSubjectValues() {
		subjects = append(subjects, string(subject))
	}
	resp.Schema = schema.Schema{
		Description: "Manages an Uptrace routing rule: a filter over the alerts or the incidents of a " +
			"project, and the notification channels a match is delivered to. An alert matches " +
			"when its monitor is in the rule's scope, it satisfies every one of its matchers, and the " +
			"expression holds. Every active routing rule that matches delivers, so routing rules " +
			"have no order. One paused in Uptrace delivers nothing until it resumes, and this resource " +
			"does not show the pause. Requires an app version that serves `/internal/v1/projects/{project_id}/routing-rules`.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Computed:      true,
				Description:   "Routing rule ID.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"project_id": schema.StringAttribute{
				Required:      true,
				Description:   "Project ID this routing rule belongs to. Changing this forces recreation.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"name": schema.StringAttribute{
				Required:    true,
				Description: "Routing rule name.",
			},
			"subject": schema.StringAttribute{
				Optional: true,
				Computed: true,
				Default:  stringdefault.StaticString(string(api.RoutingRuleSubjectAlert)),
				Description: "What the rule notifies about: alert for the events of the alerts it matches, " +
					"incident for the incidents it matches. Defaults to alert. A rule about incidents " +
					"holds no expression, and its matchers read incident.priority, alert.monitor_tag and " +
					"alert attributes: one alert in the incident must satisfy them all, " +
					"unless all_monitors is true and no matcher reads anything but incident.priority. A rule about incidents requires an app version that serves `subject` on routing rules.",
				Validators: []validator.String{stringvalidator.OneOf(subjects...)},
			},
			"all_monitors": schema.BoolAttribute{
				Optional:    true,
				Computed:    true,
				Default:     booldefault.StaticBool(false),
				Description: "Put every monitor of the project in scope. Defaults to false: only the monitors in monitor_ids are.",
			},
			"monitor_ids": schema.SetAttribute{
				Optional:    true,
				Computed:    true,
				ElementType: types.StringType,
				Default:     setdefault.StaticValue(types.SetValueMust(types.StringType, []attr.Value{})),
				Description: "The monitors in scope, such as uptrace_threshold_monitor.id. Name one at least when all_monitors is false, and none when it is true.",
				// A null element would reach request as "", which does not parse.
				Validators: []validator.Set{setvalidator.NoNullValues()},
			},
			"matchers": schema.ListNestedAttribute{
				Optional: true,
				Computed: true,
				Default: listdefault.StaticValue(types.ListValueMust(
					types.ObjectType{AttrTypes: matcherAttrTypes}, []attr.Value{})),
				Description: "The conditions the alert or the incident must satisfy, combined as AND. Omitted or empty, the rule imposes no condition.",
				NestedObject: schema.NestedAttributeObject{
					Attributes: map[string]schema.Attribute{
						"key": schema.StringAttribute{
							Required: true,
							Description: "What the matcher reads: a pseudo key, alert.priority, alert.monitor_tag, alert.type, " +
								"alert.symptom or alert.category, else the key of an alert attribute, such as service_name. " +
								"An alert with no symptom or no category satisfies != of that key and not =. " +
								"A model has 3 seconds to classify an alert before its first notification. " +
								"When none answers in that time, and no alert policy sets the values, " +
								"a rule with = does not deliver that notification. " +
								"A rule about incidents reads incident.priority, the priority of the incident, " +
								"and the attributes and alert.monitor_tag of an alert in it, and no other pseudo key.",
							Validators: []validator.String{stringvalidator.LengthAtLeast(1)},
						},
						"op": schema.StringAttribute{
							Required: true,
							Description: "How the values of key are compared with value: =, !=, " +
								"~ (an RE2 regular expression), exists or not exists. alert.priority, " +
								"alert.type, alert.symptom, alert.category and incident.priority take = and !=; alert.monitor_tag " +
								"takes every op but ~.",
							Validators: []validator.String{stringvalidator.OneOf(ops...)},
						},
						"value": schema.ListAttribute{
							Optional:    true,
							Computed:    true,
							ElementType: types.StringType,
							Default:     listdefault.StaticValue(types.ListValueMust(types.StringType, []attr.Value{})),
							Description: "What op compares with: one value at least for = and !=, one pattern " +
								"for ~, none for exists and not exists. alert.priority and incident.priority take " +
								"info, low, medium and high; alert.type takes threshold, anomaly, outlier, forecast, error and slo; " +
								"alert.symptom takes availability, redundancy, latency, errors, saturation, staleness " +
								"and throughput; alert.category takes server_application, client_application, database, " +
								"network, infrastructure and external_dependency.",
							// A null element would be sent as "".
							Validators: []validator.List{listvalidator.NoNullValues()},
						},
					},
				},
			},
			"channel_ids": schema.SetAttribute{
				Required:    true,
				ElementType: types.StringType,
				Description: "The channels a match is delivered to, such as uptrace_slack_channel.id: one at least, each a channel of the project.",
				// A null element would reach request as "", which does not parse.
				Validators: []validator.Set{setvalidator.SizeBetween(1, maxChannels), setvalidator.NoNullValues()},
			},
			"expression": schema.StringAttribute{
				Optional: true,
				Description: "A condition over the monitor and the alert in the expr language, tested after the " +
					"matchers, such as `\"team:backend\" in monitorTags()`; the channel condition of v0.4.0 " +
					"moves here as it was. Omit it for none, as a rule about incidents must.",
				// The server answers an empty expression as none, which reads back null.
				Validators: []validator.String{stringvalidator.LengthAtLeast(1)},
			},
		},
	}
}

func (r *RoutingRuleResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.client = tfutil.FromProviderData[client.Client](req.ProviderData, &resp.Diagnostics)
}

// ValidateConfig holds the scope and each matcher's values to the rules the
// server enforces, so a configuration it would refuse fails before a plan
// asks it. It also refuses a monitor or channel ID with a leading zero, which
// the state writes back without it (terraform:QS-1). A value still unknown is
// left to the plan.
func (r *RoutingRuleResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var cfg routingRuleModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &cfg)...)
	if resp.Diagnostics.HasError() {
		return
	}

	// The monitor and channel IDs, as the state writes them back. A null or
	// unknown set or object holds no element.
	for _, elem := range cfg.MonitorIDs.Elements() {
		if id, ok := elem.(types.String); ok {
			resp.Diagnostics.Append(validateID(path.Root("monitor_ids").AtSetValue(id), "monitor ID", id)...)
		}
	}
	for _, elem := range cfg.ChannelIDs.Elements() {
		if id, ok := elem.(types.String); ok {
			resp.Diagnostics.Append(validateID(path.Root("channel_ids").AtSetValue(id), "channel ID", id)...)
		}
	}

	// The scope: every monitor, or one monitor at least.
	if !cfg.AllMonitors.IsUnknown() && !cfg.MonitorIDs.IsUnknown() {
		allMonitors := cfg.AllMonitors.ValueBool()
		monitorCount := len(cfg.MonitorIDs.Elements())
		switch {
		case allMonitors && monitorCount > 0:
			resp.Diagnostics.AddAttributeError(path.Root("monitor_ids"), "unexpected monitor_ids",
				"monitor_ids must be empty when all_monitors is true.")
		case !allMonitors && monitorCount == 0:
			resp.Diagnostics.AddAttributeError(path.Root("monitor_ids"), "monitor_ids is required",
				"name one monitor at least in monitor_ids, or set all_monitors = true.")
		}
	}

	// The values each op takes.
	if cfg.Matchers.IsNull() || cfg.Matchers.IsUnknown() {
		return
	}
	for i, elem := range cfg.Matchers.Elements() {
		obj, ok := elem.(types.Object)
		if !ok || obj.IsNull() || obj.IsUnknown() {
			continue
		}
		var m matcherModel
		diags := obj.As(ctx, &m, basetypes.ObjectAsOptions{})
		resp.Diagnostics.Append(diags...)
		if diags.HasError() {
			return
		}
		if m.Op.IsNull() || m.Op.IsUnknown() || m.Value.IsUnknown() {
			continue
		}
		op := api.AlertMatchOp(m.Op.ValueString())
		count := len(m.Value.Elements())
		var want string
		switch {
		case (op == api.AlertMatchOpEqual || op == api.AlertMatchOpNotEqual) && count == 0:
			want = "one value at least"
		case op == api.AlertMatchOpRegexp && count != 1:
			want = "one pattern"
		case (op == api.AlertMatchOpExists || op == api.AlertMatchOpNotExists) && count > 0:
			want = "no value"
		default:
			continue
		}
		resp.Diagnostics.AddAttributeError(path.Root("matchers").AtListIndex(i).AtName("value"), "invalid value",
			fmt.Sprintf("op %q takes %s, got %d.", op, want, count))
	}
}

// validateID refuses an ID at at that is not a decimal integer, or that is
// one written with a leading zero. A null or unknown id passes.
func validateID(at path.Path, what string, id types.String) diag.Diagnostics {
	var diags diag.Diagnostics
	if id.IsNull() || id.IsUnknown() {
		return diags
	}
	text := id.ValueString()
	n, err := strconv.ParseUint(text, 10, 64)
	if err != nil {
		diags.AddAttributeError(at, "invalid "+what, fmt.Sprintf("expected a decimal integer, got %q", text))
		return diags
	}
	if err := tfutil.CheckCanonicalID(what, n, text); err != nil {
		diags.AddAttributeError(at, "invalid "+what, err.Error())
	}
	return diags
}

// ModifyPlan asks the server whether it would save the routing rule the plan
// creates or changes (tfutil.CheckPlanOnServer), with the body the apply would
// send. It checks what the save checks: the scope's monitors and the channels
// belong to the project, the matchers and the expression. It implements
// ADR-1551.
func (r *RoutingRuleResource) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	tfutil.CheckPlanOnServer(ctx, r.client, req, resp, tfutil.ServerCheck[routingRuleModel]{
		ForcesNew: []path.Path{path.Root("project_id")},
		Create: func(ctx context.Context, plan *routingRuleModel) ([]tfutil.ServerCall, diag.Diagnostics) {
			projectID, diags := plan.parseProjectID()
			body, d := plan.request(ctx)
			diags.Append(d...)
			if diags.HasError() {
				return nil, diags
			}
			return []tfutil.ServerCall{{What: "routing rule", Send: func(ctx context.Context) error {
				_, err := r.client.API.ValidateRoutingRuleCreate(ctx,
					api.ValidateRoutingRuleCreateRequest{ProjectID: projectID}, *body)
				return err
			}}}, diags
		},
		Update: func(ctx context.Context, plan, state *routingRuleModel) ([]tfutil.ServerCall, diag.Diagnostics) {
			projectID, diags := plan.parseProjectID()
			ruleID, d := state.parseID()
			diags.Append(d...)
			body, d := plan.request(ctx)
			diags.Append(d...)
			if diags.HasError() {
				return nil, diags
			}
			return []tfutil.ServerCall{{What: "routing rule", Send: func(ctx context.Context) error {
				_, err := r.client.API.ValidateRoutingRuleUpdate(ctx,
					api.ValidateRoutingRuleUpdateRequest{ProjectID: projectID, RoutingRuleID: ruleID}, *body)
				return err
			}}}, diags
		},
	})
}

func (r *RoutingRuleResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan routingRuleModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	projectID, diags := plan.parseProjectID()
	resp.Diagnostics.Append(diags...)
	body, diags := plan.request(ctx)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}

	tflog.Info(ctx, "creating routing rule", map[string]any{"project_id": projectID, "name": body.Name})
	out, err := r.client.API.CreateRoutingRule(ctx, api.CreateRoutingRuleRequest{ProjectID: projectID}, *body)
	if err != nil {
		tfutil.AddAPIError(&resp.Diagnostics, "create routing rule failed", err)
		return
	}
	resp.Diagnostics.Append(plan.apply(ctx, &out.RoutingRule)...)
	if resp.Diagnostics.HasError() {
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *RoutingRuleResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state routingRuleModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	projectID, diags := state.parseProjectID()
	resp.Diagnostics.Append(diags...)
	ruleID, diags := state.parseID()
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}

	out, err := r.client.API.GetRoutingRule(ctx, api.GetRoutingRuleRequest{ProjectID: projectID, RoutingRuleID: ruleID})
	if err != nil {
		if client.IsNotFound(err) {
			resp.State.RemoveResource(ctx)
			return
		}
		tfutil.AddAPIError(&resp.Diagnostics, "read routing rule failed", err)
		return
	}
	resp.Diagnostics.Append(state.apply(ctx, &out.RoutingRule)...)
	if resp.Diagnostics.HasError() {
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *RoutingRuleResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan routingRuleModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	projectID, diags := plan.parseProjectID()
	resp.Diagnostics.Append(diags...)
	ruleID, diags := plan.parseID()
	resp.Diagnostics.Append(diags...)
	body, diags := plan.request(ctx)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}

	tflog.Info(ctx, "updating routing rule", map[string]any{"id": ruleID})
	out, err := r.client.API.UpdateRoutingRule(ctx,
		api.UpdateRoutingRuleRequest{ProjectID: projectID, RoutingRuleID: ruleID}, *body)
	if err != nil {
		tfutil.AddAPIError(&resp.Diagnostics, "update routing rule failed", err)
		return
	}
	resp.Diagnostics.Append(plan.apply(ctx, &out.RoutingRule)...)
	if resp.Diagnostics.HasError() {
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *RoutingRuleResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state routingRuleModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	projectID, diags := state.parseProjectID()
	resp.Diagnostics.Append(diags...)
	ruleID, diags := state.parseID()
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}

	tflog.Info(ctx, "deleting routing rule", map[string]any{"id": ruleID})
	_, err := r.client.API.DeleteRoutingRule(ctx, api.DeleteRoutingRuleRequest{ProjectID: projectID, RoutingRuleID: ruleID})
	if err != nil && !client.IsNotFound(err) {
		tfutil.AddAPIError(&resp.Diagnostics, "delete routing rule failed", err)
	}
}

// ImportState accepts "<project_id>:<routing_rule_id>".
func (r *RoutingRuleResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	tfutil.ImportStateCompoundID(ctx, req, resp,
		tfutil.ImportField{Name: "project_id", Parse: tfutil.ParseUint32},
		tfutil.ImportField{Name: "routing_rule_id", Parse: tfutil.ParseUint64},
	)
}

// parseProjectID parses project_id.
func (m *routingRuleModel) parseProjectID() (uint32, diag.Diagnostics) {
	var diags diag.Diagnostics
	id, err := strconv.ParseUint(m.ProjectID.ValueString(), 10, 32)
	if err != nil {
		diags.AddAttributeError(path.Root("project_id"), "invalid project_id", err.Error())
	}
	return uint32(id), diags
}

// parseID parses id, the routing rule ID.
func (m *routingRuleModel) parseID() (uint64, diag.Diagnostics) {
	var diags diag.Diagnostics
	id, err := strconv.ParseUint(m.ID.ValueString(), 10, 64)
	if err != nil {
		diags.AddError("invalid routing rule ID", err.Error())
	}
	return id, diags
}

// request returns the body that creates or rewrites the routing rule m holds.
// A save replaces the whole rule, so the body states every field: an omitted
// expression is sent empty, which means none. The one it leaves out is the subject
// alert, which the server takes from its absence, because an app version from before
// the subject refuses the key.
func (m *routingRuleModel) request(ctx context.Context) (*api.RoutingRuleRequest, diag.Diagnostics) {
	expression := m.Expression.ValueString()
	body := &api.RoutingRuleRequest{
		Name:        m.Name.ValueString(),
		AllMonitors: m.AllMonitors.ValueBool(),
		Matchers:    []api.AlertMatcherInput{},
		Expression:  &expression,
	}
	if subject := api.RoutingRuleSubject(m.Subject.ValueString()); subject != api.RoutingRuleSubjectAlert {
		body.Subject = &subject
	}

	monitorIDs, diags := tfutil.Uint64sFromSet(ctx, path.Root("monitor_ids"), m.MonitorIDs)
	if diags.HasError() {
		return nil, diags
	}
	body.MonitorIDs = monitorIDs

	channelIDs, d := tfutil.Uint64sFromSet(ctx, path.Root("channel_ids"), m.ChannelIDs)
	diags.Append(d...)
	if diags.HasError() {
		return nil, diags
	}
	body.ChannelIDs = channelIDs

	if !m.Matchers.IsNull() && !m.Matchers.IsUnknown() {
		var matchers []matcherModel
		diags.Append(m.Matchers.ElementsAs(ctx, &matchers, false)...)
		for _, matcher := range matchers {
			value := []string{}
			if !matcher.Value.IsNull() && !matcher.Value.IsUnknown() {
				diags.Append(matcher.Value.ElementsAs(ctx, &value, false)...)
			}
			body.Matchers = append(body.Matchers, api.AlertMatcherInput{
				Key:   matcher.Key.ValueString(),
				Op:    api.AlertMatchOp(matcher.Op.ValueString()),
				Value: value,
			})
		}
	}

	if diags.HasError() {
		return nil, diags
	}
	return body, diags
}

// apply writes the routing rule the server returned onto m. The server serves
// the monitors and the channels in ID order, which the sets ignore, and keeps
// the order of the matchers and of their values.
func (m *routingRuleModel) apply(ctx context.Context, rule *api.RoutingRule) diag.Diagnostics {
	var diags diag.Diagnostics

	m.ID = types.StringValue(strconv.FormatUint(rule.ID, 10))
	m.Name = types.StringValue(rule.Name)
	// An app version from before the subject answers none, and its rules are all
	// about alerts.
	m.Subject = types.StringValue(string(cmp.Or(rule.Subject, api.RoutingRuleSubjectAlert)))
	m.AllMonitors = types.BoolValue(rule.AllMonitors)
	// The server answers none as "", and a configuration states none by
	// omitting the attribute.
	m.Expression = types.StringNull()
	if rule.Expression != "" {
		m.Expression = types.StringValue(rule.Expression)
	}

	monitorIDs, d := tfutil.SetFromUint64s(rule.MonitorIDs)
	diags.Append(d...)
	m.MonitorIDs = monitorIDs

	elems := make([]attr.Value, 0, len(rule.Matchers))
	for _, matcher := range rule.Matchers {
		value, d := types.ListValueFrom(ctx, types.StringType, tfutil.NonNilStrings(matcher.Value))
		diags.Append(d...)
		obj, d := types.ObjectValue(matcherAttrTypes, map[string]attr.Value{
			"key":   types.StringValue(matcher.Key),
			"op":    types.StringValue(matcher.Op),
			"value": value,
		})
		diags.Append(d...)
		elems = append(elems, obj)
	}
	matchers, d := types.ListValue(types.ObjectType{AttrTypes: matcherAttrTypes}, elems)
	diags.Append(d...)
	m.Matchers = matchers

	channelIDs, d := tfutil.SetFromUint64s(rule.ChannelIDs)
	diags.Append(d...)
	m.ChannelIDs = channelIDs

	return diags
}
