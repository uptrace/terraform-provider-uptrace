package notifchan

import (
	"context"
	"encoding/json"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/uptrace/terraform/api"
	"github.com/uptrace/terraform/client"
	"github.com/uptrace/terraform/tfutil"
)

var (
	_ resource.Resource                   = &AlertmanagerChannelResource{}
	_ resource.ResourceWithConfigure      = &AlertmanagerChannelResource{}
	_ resource.ResourceWithImportState    = &AlertmanagerChannelResource{}
	_ resource.ResourceWithUpgradeState   = &AlertmanagerChannelResource{}
	_ resource.ResourceWithModifyPlan     = &AlertmanagerChannelResource{}
	_ resource.ResourceWithValidateConfig = &AlertmanagerChannelResource{}
)

type AlertmanagerChannelResource struct {
	client *client.Client
}

func NewAlertmanagerChannelResource() resource.Resource {
	return &AlertmanagerChannelResource{}
}

type alertmanagerChannelModel struct {
	ID        types.String `tfsdk:"id"`
	ProjectID types.String `tfsdk:"project_id"`
	Name      types.String `tfsdk:"name"`
	Status    types.String `tfsdk:"status"`
	RateLimit types.Object `tfsdk:"rate_limit"`

	URL        types.String `tfsdk:"url"`
	AuthMethod types.String `tfsdk:"auth_method"`
	Username   types.String `tfsdk:"username"`
	Password   types.String `tfsdk:"password"`
	Token      types.String `tfsdk:"token"`
}

func (m *alertmanagerChannelModel) httpAuth() httpAuthFields {
	return httpAuthFields{
		AuthMethod: &m.AuthMethod, Username: &m.Username, Password: &m.Password, Token: &m.Token,
	}
}

var alertmanagerCRUD = channelCRUD[alertmanagerChannelModel]{
	TypeName:  "alertmanager_channel",
	ProjectID: func(m *alertmanagerChannelModel) types.String { return m.ProjectID },
	ID:        func(m *alertmanagerChannelModel) types.String { return m.ID },
	Name:      func(m *alertmanagerChannelModel) types.String { return m.Name },
	Build:     buildAlertmanagerRequest,
	Apply:     applyAlertmanagerToModel,
}

func (r *AlertmanagerChannelResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_alertmanager_channel"
}

func (r *AlertmanagerChannelResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	attrs := sharedAttributes()
	attrs["url"] = schema.StringAttribute{
		Required:    true,
		Description: "Alertmanager API endpoint URL.",
	}
	addHTTPAuthAttributes(attrs, "")
	resp.Schema = schema.Schema{
		Version:     channelSchemaVersion,
		Description: "Manages an Uptrace Alertmanager notification channel. Requires an app version that serves `/internal/v1/projects/{project_id}/routing-rules`.",
		Attributes:  attrs,
	}
}

func (r *AlertmanagerChannelResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.client = tfutil.FromProviderData[client.Client](req.ProviderData, &resp.Diagnostics)
}

func (r *AlertmanagerChannelResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var cfg alertmanagerChannelModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &cfg)...)
	if resp.Diagnostics.HasError() {
		return
	}
	runAlertmanagerAuthValidators(&cfg, &resp.Diagnostics)
}

func runAlertmanagerAuthValidators(cfg *alertmanagerChannelModel, diags *diag.Diagnostics) {
	validateHTTPAuth(cfg.httpAuth(), diags)
}

// ModifyPlan asks the server whether it would save the channel the plan
// creates or changes (channelModifyPlan).
func (r *AlertmanagerChannelResource) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	channelModifyPlan(ctx, r.client, req, resp, alertmanagerCRUD)
}

func (r *AlertmanagerChannelResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan alertmanagerChannelModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	resp.Diagnostics.Append(channelCreate(ctx, r.client, &plan, alertmanagerCRUD)...)
	if resp.Diagnostics.HasError() {
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *AlertmanagerChannelResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state alertmanagerChannelModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	remove, diags := channelRead(ctx, r.client, &state, alertmanagerCRUD)
	resp.Diagnostics.Append(diags...)
	if remove {
		resp.State.RemoveResource(ctx)
		return
	}
	if resp.Diagnostics.HasError() {
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *AlertmanagerChannelResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan alertmanagerChannelModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	resp.Diagnostics.Append(channelUpdate(ctx, r.client, &plan, alertmanagerCRUD)...)
	if resp.Diagnostics.HasError() {
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *AlertmanagerChannelResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state alertmanagerChannelModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	resp.Diagnostics.Append(channelDelete(ctx, r.client, &state, alertmanagerCRUD)...)
}

// ImportState accepts "<project_id>:<channel_id>".
func (r *AlertmanagerChannelResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	importChannel(ctx, req, resp)
}

func buildAlertmanagerRequest(ctx context.Context, m *alertmanagerChannelModel) (*channelRequest, diag.Diagnostics) {
	var diags diag.Diagnostics

	body := &channelRequest{Type: "alertmanager"}
	diags.Append(buildSharedRequest(ctx, sharedFields{
		Name: &m.Name, RateLimit: &m.RateLimit,
	}, body)...)
	if diags.HasError() {
		return nil, diags
	}

	//exhaustruct:enforce
	body.Params = api.AlertmanagerParams{
		HTTPAuth: buildHTTPAuth(m.httpAuth()),
		URL:      m.URL.ValueString(),
	}

	return body, diags
}

func applyAlertmanagerToModel(ctx context.Context, ch *channelResponse, dst *alertmanagerChannelModel) diag.Diagnostics {
	var diags diag.Diagnostics

	rejectChannelType("alertmanager", ch, &diags)
	if diags.HasError() {
		return diags
	}

	diags.Append(applyShared(ctx, ch, sharedFields{
		ID: &dst.ID, Name: &dst.Name, Status: &dst.Status, RateLimit: &dst.RateLimit,
	})...)
	if diags.HasError() {
		return diags
	}

	var p api.AlertmanagerParams
	if err := json.Unmarshal(ch.Params, &p); err != nil {
		diags.AddWarning("failed to decode alertmanager params", err.Error())
		return diags
	}
	dst.URL = types.StringValue(p.URL)
	applyHTTPAuth(p.HTTPAuth, dst.httpAuth())

	return diags
}

// UpgradeState drops the routing attributes from a state that an earlier
// version stored (channelStateUpgraders).
func (r *AlertmanagerChannelResource) UpgradeState(context.Context) map[int64]resource.StateUpgrader {
	return channelStateUpgraders()
}
