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
	_ resource.Resource                 = &TelegramChannelResource{}
	_ resource.ResourceWithConfigure    = &TelegramChannelResource{}
	_ resource.ResourceWithImportState  = &TelegramChannelResource{}
	_ resource.ResourceWithUpgradeState = &TelegramChannelResource{}
	_ resource.ResourceWithModifyPlan   = &TelegramChannelResource{}
)

type TelegramChannelResource struct {
	client *client.Client
}

func NewTelegramChannelResource() resource.Resource {
	return &TelegramChannelResource{}
}

type telegramChannelModel struct {
	ID        types.String `tfsdk:"id"`
	ProjectID types.String `tfsdk:"project_id"`
	Name      types.String `tfsdk:"name"`
	Status    types.String `tfsdk:"status"`
	RateLimit types.Object `tfsdk:"rate_limit"`

	ChatID types.Int64 `tfsdk:"chat_id"`
}

var telegramCRUD = channelCRUD[telegramChannelModel]{
	TypeName:  "telegram_channel",
	ProjectID: func(m *telegramChannelModel) types.String { return m.ProjectID },
	ID:        func(m *telegramChannelModel) types.String { return m.ID },
	Name:      func(m *telegramChannelModel) types.String { return m.Name },
	Build:     buildTelegramRequest,
	Apply:     applyTelegramToModel,
}

func (r *TelegramChannelResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_telegram_channel"
}

func (r *TelegramChannelResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	attrs := sharedAttributes()
	attrs["chat_id"] = schema.Int64Attribute{
		Required:    true,
		Description: "Telegram chat ID.",
	}
	resp.Schema = schema.Schema{
		Version:     channelSchemaVersion,
		Description: "Manages an Uptrace Telegram notification channel. Requires an app version that serves `/internal/v1/projects/{project_id}/routing-rules`.",
		Attributes:  attrs,
	}
}

func (r *TelegramChannelResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.client = tfutil.FromProviderData[client.Client](req.ProviderData, &resp.Diagnostics)
}

// ModifyPlan asks the server whether it would save the channel the plan
// creates or changes (channelModifyPlan).
func (r *TelegramChannelResource) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	channelModifyPlan(ctx, r.client, req, resp, telegramCRUD)
}

func (r *TelegramChannelResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan telegramChannelModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	resp.Diagnostics.Append(channelCreate(ctx, r.client, &plan, telegramCRUD)...)
	if resp.Diagnostics.HasError() {
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *TelegramChannelResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state telegramChannelModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	remove, diags := channelRead(ctx, r.client, &state, telegramCRUD)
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

func (r *TelegramChannelResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan telegramChannelModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	resp.Diagnostics.Append(channelUpdate(ctx, r.client, &plan, telegramCRUD)...)
	if resp.Diagnostics.HasError() {
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *TelegramChannelResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state telegramChannelModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	resp.Diagnostics.Append(channelDelete(ctx, r.client, &state, telegramCRUD)...)
}

// ImportState accepts "<project_id>:<channel_id>".
func (r *TelegramChannelResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	importChannel(ctx, req, resp)
}

func buildTelegramRequest(ctx context.Context, m *telegramChannelModel) (*channelRequest, diag.Diagnostics) {
	var diags diag.Diagnostics

	body := &channelRequest{Type: "telegram"}
	diags.Append(buildSharedRequest(ctx, sharedFields{
		Name: &m.Name, RateLimit: &m.RateLimit,
	}, body)...)
	if diags.HasError() {
		return nil, diags
	}

	//exhaustruct:enforce
	body.Params = api.TelegramParams{
		ChatID: m.ChatID.ValueInt64(),
	}

	return body, diags
}

func applyTelegramToModel(ctx context.Context, ch *channelResponse, dst *telegramChannelModel) diag.Diagnostics {
	var diags diag.Diagnostics

	rejectChannelType("telegram", ch, &diags)
	if diags.HasError() {
		return diags
	}

	diags.Append(applyShared(ctx, ch, sharedFields{
		ID: &dst.ID, Name: &dst.Name, Status: &dst.Status, RateLimit: &dst.RateLimit,
	})...)
	if diags.HasError() {
		return diags
	}

	var p api.TelegramParams
	if err := json.Unmarshal(ch.Params, &p); err != nil {
		diags.AddWarning("failed to decode telegram params", err.Error())
		return diags
	}
	dst.ChatID = types.Int64Value(p.ChatID)

	return diags
}

// UpgradeState drops the routing attributes from a state that an earlier
// version stored (channelStateUpgraders).
func (r *TelegramChannelResource) UpgradeState(context.Context) map[int64]resource.StateUpgrader {
	return channelStateUpgraders()
}
