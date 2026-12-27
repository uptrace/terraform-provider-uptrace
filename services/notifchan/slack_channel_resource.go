package notifchan

import (
	"context"
	"encoding/json"

	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/uptrace/terraform/api"
	"github.com/uptrace/terraform/client"
	"github.com/uptrace/terraform/tfutil"
)

var (
	_ resource.Resource                   = &SlackChannelResource{}
	_ resource.ResourceWithConfigure      = &SlackChannelResource{}
	_ resource.ResourceWithImportState    = &SlackChannelResource{}
	_ resource.ResourceWithUpgradeState   = &SlackChannelResource{}
	_ resource.ResourceWithModifyPlan     = &SlackChannelResource{}
	_ resource.ResourceWithValidateConfig = &SlackChannelResource{}
)

var slackAuthMethods = []string{"webhook", "token"}

type SlackChannelResource struct {
	client *client.Client
}

func NewSlackChannelResource() resource.Resource {
	return &SlackChannelResource{}
}

type slackChannelModel struct {
	ID        types.String `tfsdk:"id"`
	ProjectID types.String `tfsdk:"project_id"`
	Name      types.String `tfsdk:"name"`
	Status    types.String `tfsdk:"status"`
	RateLimit types.Object `tfsdk:"rate_limit"`

	AuthMethod types.String `tfsdk:"auth_method"`
	WebhookURL types.String `tfsdk:"webhook_url"`
	Token      types.String `tfsdk:"token"`
	Channel    types.String `tfsdk:"channel"`
}

var slackCRUD = channelCRUD[slackChannelModel]{
	TypeName:  "slack_channel",
	ProjectID: func(m *slackChannelModel) types.String { return m.ProjectID },
	ID:        func(m *slackChannelModel) types.String { return m.ID },
	Name:      func(m *slackChannelModel) types.String { return m.Name },
	Build:     buildSlackRequest,
	Apply:     applySlackToModel,
}

func (r *SlackChannelResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_slack_channel"
}

func (r *SlackChannelResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	attrs := sharedAttributes()
	attrs["auth_method"] = schema.StringAttribute{
		Required:    true,
		Description: "Authentication method: webhook or token.",
		Validators: []validator.String{
			stringvalidator.OneOf(slackAuthMethods...),
		},
	}
	attrs["webhook_url"] = schema.StringAttribute{
		Optional:    true,
		Sensitive:   true,
		Description: "Slack webhook URL (required when auth_method is webhook).",
	}
	attrs["token"] = schema.StringAttribute{
		Optional:    true,
		Sensitive:   true,
		Description: "Slack bot token (required when auth_method is token).",
	}
	attrs["channel"] = schema.StringAttribute{
		Optional:    true,
		Description: "Slack channel or user (required when auth_method is token).",
	}
	resp.Schema = schema.Schema{
		Version:     channelSchemaVersion,
		Description: "Manages an Uptrace Slack notification channel. Requires an app version that serves `/internal/v1/projects/{project_id}/routing-rules`.",
		Attributes:  attrs,
	}
}

func (r *SlackChannelResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.client = tfutil.FromProviderData[client.Client](req.ProviderData, &resp.Diagnostics)
}

func (r *SlackChannelResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var cfg slackChannelModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &cfg)...)
	if resp.Diagnostics.HasError() {
		return
	}

	if cfg.AuthMethod.IsUnknown() || cfg.AuthMethod.IsNull() {
		return
	}
	switch cfg.AuthMethod.ValueString() {
	case "webhook":
		requireField(cfg.WebhookURL, path.Root("webhook_url"), `auth_method is "webhook"`, &resp.Diagnostics)
		forbidField(cfg.Token, path.Root("token"), `auth_method is "webhook"`, &resp.Diagnostics)
		forbidField(cfg.Channel, path.Root("channel"), `auth_method is "webhook"`, &resp.Diagnostics)
	case "token":
		requireField(cfg.Token, path.Root("token"), `auth_method is "token"`, &resp.Diagnostics)
		requireField(cfg.Channel, path.Root("channel"), `auth_method is "token"`, &resp.Diagnostics)
		forbidField(cfg.WebhookURL, path.Root("webhook_url"), `auth_method is "token"`, &resp.Diagnostics)
	}
}

// ModifyPlan asks the server whether it would save the channel the plan
// creates or changes (channelModifyPlan).
func (r *SlackChannelResource) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	channelModifyPlan(ctx, r.client, req, resp, slackCRUD)
}

func (r *SlackChannelResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan slackChannelModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	resp.Diagnostics.Append(channelCreate(ctx, r.client, &plan, slackCRUD)...)
	if resp.Diagnostics.HasError() {
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *SlackChannelResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state slackChannelModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	remove, diags := channelRead(ctx, r.client, &state, slackCRUD)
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

func (r *SlackChannelResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan slackChannelModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	resp.Diagnostics.Append(channelUpdate(ctx, r.client, &plan, slackCRUD)...)
	if resp.Diagnostics.HasError() {
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *SlackChannelResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state slackChannelModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	resp.Diagnostics.Append(channelDelete(ctx, r.client, &state, slackCRUD)...)
}

// ImportState accepts "<project_id>:<channel_id>".
func (r *SlackChannelResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	importChannel(ctx, req, resp)
}

func buildSlackRequest(ctx context.Context, m *slackChannelModel) (*channelRequest, diag.Diagnostics) {
	var diags diag.Diagnostics

	body := &channelRequest{Type: "slack"}
	diags.Append(buildSharedRequest(ctx, sharedFields{
		Name: &m.Name, RateLimit: &m.RateLimit,
	}, body)...)
	if diags.HasError() {
		return nil, diags
	}

	// The server requires every key; the ones the auth method does not use go
	// as empty strings.
	//exhaustruct:enforce
	body.Params = api.SlackParams{
		AuthMethod: api.SlackAuthMethod(m.AuthMethod.ValueString()),
		WebhookURL: m.WebhookURL.ValueString(),
		Token:      m.Token.ValueString(),
		Channel:    m.Channel.ValueString(),
	}

	return body, diags
}

func applySlackToModel(ctx context.Context, ch *channelResponse, dst *slackChannelModel) diag.Diagnostics {
	var diags diag.Diagnostics

	rejectChannelType("slack", ch, &diags)
	if diags.HasError() {
		return diags
	}

	diags.Append(applyShared(ctx, ch, sharedFields{
		ID: &dst.ID, Name: &dst.Name, Status: &dst.Status, RateLimit: &dst.RateLimit,
	})...)
	if diags.HasError() {
		return diags
	}

	var p api.SlackParams
	if err := json.Unmarshal(ch.Params, &p); err != nil {
		diags.AddWarning("failed to decode slack params", err.Error())
		return diags
	}
	dst.AuthMethod = tfutil.EnumToValue(&p.AuthMethod)
	dst.WebhookURL = tfutil.PreserveIfEmpty(p.WebhookURL, dst.WebhookURL)
	dst.Token = tfutil.PreserveIfEmpty(p.Token, dst.Token)
	dst.Channel = tfutil.PreserveIfEmpty(p.Channel, dst.Channel)

	return diags
}

// UpgradeState drops the routing attributes from a state that an earlier
// version stored (channelStateUpgraders).
func (r *SlackChannelResource) UpgradeState(context.Context) map[int64]resource.StateUpgrader {
	return channelStateUpgraders()
}
