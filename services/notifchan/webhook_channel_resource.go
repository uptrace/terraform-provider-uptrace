package notifchan

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/uptrace/terraform/api"
	"github.com/uptrace/terraform/client"
	"github.com/uptrace/terraform/tfutil"
)

var (
	_ resource.Resource                   = &WebhookChannelResource{}
	_ resource.ResourceWithConfigure      = &WebhookChannelResource{}
	_ resource.ResourceWithImportState    = &WebhookChannelResource{}
	_ resource.ResourceWithUpgradeState   = &WebhookChannelResource{}
	_ resource.ResourceWithModifyPlan     = &WebhookChannelResource{}
	_ resource.ResourceWithValidateConfig = &WebhookChannelResource{}
)

type WebhookChannelResource struct {
	client *client.Client
}

func NewWebhookChannelResource() resource.Resource {
	return &WebhookChannelResource{}
}

type webhookChannelModel struct {
	ID        types.String `tfsdk:"id"`
	ProjectID types.String `tfsdk:"project_id"`
	Name      types.String `tfsdk:"name"`
	Status    types.String `tfsdk:"status"`
	RateLimit types.Object `tfsdk:"rate_limit"`

	URL        types.String `tfsdk:"url"`
	HideURL    types.Bool   `tfsdk:"hide_url"`
	AuthMethod types.String `tfsdk:"auth_method"`
	Username   types.String `tfsdk:"username"`
	Password   types.String `tfsdk:"password"`
	Token      types.String `tfsdk:"token"`
	Payload    types.String `tfsdk:"payload"`
}

func (m *webhookChannelModel) httpAuth() httpAuthFields {
	return httpAuthFields{
		AuthMethod: &m.AuthMethod, Username: &m.Username, Password: &m.Password, Token: &m.Token,
	}
}

var webhookCRUD = channelCRUD[webhookChannelModel]{
	TypeName:  "webhook_channel",
	ProjectID: func(m *webhookChannelModel) types.String { return m.ProjectID },
	ID:        func(m *webhookChannelModel) types.String { return m.ID },
	Name:      func(m *webhookChannelModel) types.String { return m.Name },
	Build:     buildWebhookRequest,
	Apply:     applyWebhookToModel,

	KeepUnstated: keepUnstatedWebhookParams,
}

func (r *WebhookChannelResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_webhook_channel"
}

func (r *WebhookChannelResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	attrs := sharedAttributes()
	attrs["url"] = schema.StringAttribute{
		Required:    true,
		Sensitive:   true,
		Description: "Webhook URL.",
	}
	attrs["hide_url"] = schema.BoolAttribute{
		Optional: true,
		Description: "Treat the URL as a credential, for an endpoint that keeps a token in the URL. " +
			"The server then shows a mask in place of the URL to everyone who can read the channel. " +
			"Omitted leaves the setting of the channel to the server; false shows the URL.",
	}
	addHTTPAuthAttributes(attrs,
		"Omitted leaves the authentication of the channel to the server; none removes it.")
	attrs["payload"] = schema.StringAttribute{
		Optional:    true,
		Description: "Optional JSON object sent as the webhook payload. Use jsonencode() to construct.",
		Validators: []validator.String{
			jsonObjectValidator{},
		},
	}
	resp.Schema = schema.Schema{
		Version:     channelSchemaVersion,
		Description: "Manages an Uptrace Webhook notification channel. Requires an app version that serves `/internal/v1/projects/{project_id}/routing-rules`.",
		Attributes:  attrs,
	}
}

func (r *WebhookChannelResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.client = tfutil.FromProviderData[client.Client](req.ProviderData, &resp.Diagnostics)
}

func (r *WebhookChannelResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var cfg webhookChannelModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &cfg)...)
	if resp.Diagnostics.HasError() {
		return
	}
	validateHTTPAuth(cfg.httpAuth(), &resp.Diagnostics)
}

// ModifyPlan asks the server whether it would save the channel the plan
// creates or changes (channelModifyPlan).
func (r *WebhookChannelResource) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	channelModifyPlan(ctx, r.client, req, resp, webhookCRUD)
}

func (r *WebhookChannelResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan webhookChannelModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	resp.Diagnostics.Append(channelCreate(ctx, r.client, &plan, webhookCRUD)...)
	if resp.Diagnostics.HasError() {
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *WebhookChannelResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state webhookChannelModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	remove, diags := channelRead(ctx, r.client, &state, webhookCRUD)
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

func (r *WebhookChannelResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan webhookChannelModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	resp.Diagnostics.Append(channelUpdate(ctx, r.client, &plan, webhookCRUD)...)
	if resp.Diagnostics.HasError() {
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *WebhookChannelResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state webhookChannelModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	resp.Diagnostics.Append(channelDelete(ctx, r.client, &state, webhookCRUD)...)
}

// ImportState accepts "<project_id>:<channel_id>".
func (r *WebhookChannelResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	importChannel(ctx, req, resp)
}

func buildWebhookRequest(ctx context.Context, m *webhookChannelModel) (*channelRequest, diag.Diagnostics) {
	var diags diag.Diagnostics

	body := &channelRequest{Type: "webhook"}
	diags.Append(buildSharedRequest(ctx, sharedFields{
		Name: &m.Name, RateLimit: &m.RateLimit,
	}, body)...)
	if diags.HasError() {
		return nil, diags
	}

	// It stays a nil any when payload is unset, which the wire carries as null.
	var payload any
	if !m.Payload.IsNull() && !m.Payload.IsUnknown() {
		var object map[string]any
		if err := json.Unmarshal([]byte(m.Payload.ValueString()), &object); err != nil {
			diags.AddError("invalid webhook payload", err.Error())
			return nil, diags
		}
		payload = object
	}

	// The server replaces the params with these, so a param this literal left out
	// would be cleared without a trace in the plan. The mark fails the lint when
	// the contract gains one.
	//exhaustruct:enforce
	body.Params = api.WebhookParams{
		HTTPAuth: buildHTTPAuth(m.httpAuth()),
		URL:      m.URL.ValueString(),
		HideURL:  m.HideURL.ValueBool(),
		Payload:  payload,
	}

	return body, diags
}

// keepUnstatedWebhookParams sends back the stored settings that the plan leaves
// to the server: hide_url and the authentication when they are unset, and a
// payload that is no object, which the payload attribute cannot state. The
// server answers a mask in place of a secret, and takes the mask back as the
// secret it stores while the URL stays the same. For another URL it refuses the
// mask, so the plan fails until the configuration states the authentication. It
// implements ADR-0466.
func keepUnstatedWebhookParams(stored *channelResponse, plan *webhookChannelModel, body *channelRequest) error {
	var held api.WebhookParams
	if err := json.Unmarshal(stored.Params, &held); err != nil {
		return fmt.Errorf("decoding the stored webhook params: %w", err)
	}
	params, ok := body.Params.(api.WebhookParams)
	if !ok {
		return fmt.Errorf("the body holds %T, not webhook params", body.Params)
	}
	if plan.AuthMethod.IsNull() {
		params.HTTPAuth = held.HTTPAuth
	}
	if plan.HideURL.IsNull() {
		params.HideURL = held.HideURL
	}
	// Read puts any other object into the state, so the plan shows its removal.
	if object, _ := held.Payload.(map[string]any); plan.Payload.IsNull() && len(object) == 0 {
		params.Payload = held.Payload
	}
	body.Params = params
	return nil
}

func applyWebhookToModel(ctx context.Context, ch *channelResponse, dst *webhookChannelModel) diag.Diagnostics {
	var diags diag.Diagnostics

	rejectChannelType("webhook", ch, &diags)
	if diags.HasError() {
		return diags
	}

	// An import knows the IDs alone, so the state has no name yet.
	imported := dst.Name.IsNull()

	diags.Append(applyShared(ctx, ch, sharedFields{
		ID: &dst.ID, Name: &dst.Name, Status: &dst.Status, RateLimit: &dst.RateLimit,
	})...)
	if diags.HasError() {
		return diags
	}

	var p api.WebhookParams
	if err := json.Unmarshal(ch.Params, &p); err != nil {
		diags.AddWarning("failed to decode webhook params", err.Error())
		return diags
	}
	dst.URL = tfutil.PreserveIfEmpty(p.URL, dst.URL)
	// A null hide_url or auth_method of a held channel leaves the setting to the
	// server, so it stays null and the plan shows no change (ADR-0466). An import
	// shows what the server holds, and a default stays null there too.
	if !dst.HideURL.IsNull() || imported && p.HideURL {
		dst.HideURL = types.BoolValue(p.HideURL)
	}
	if !dst.AuthMethod.IsNull() || imported {
		applyHTTPAuth(p.HTTPAuth, dst.httpAuth())
	}
	// The contract states no type for the payload, so it decodes as any: an
	// object is a map, and null is nil.
	payload, _ := p.Payload.(map[string]any)
	if payloadEquivalent(dst.Payload, payload) {
		// The configured spelling stays the source of truth while the server
		// echoes the same value (an empty object included): a re-encoded
		// string would differ from the plan and fail the apply.
		return diags
	}
	if len(payload) > 0 {
		buf, err := json.Marshal(payload)
		if err != nil {
			diags.AddWarning(
				"failed to encode webhook payload",
				fmt.Sprintf("could not marshal webhook payload to JSON: %s", err.Error()),
			)
		} else {
			dst.Payload = types.StringValue(string(buf))
		}
	} else {
		dst.Payload = types.StringNull()
	}

	return diags
}

// payloadEquivalent reports whether the configured payload string decodes to
// the value the server returned. A null or unknown string is equivalent to
// nothing, so an import takes the server's value.
func payloadEquivalent(configured types.String, payload map[string]any) bool {
	if configured.IsNull() || configured.IsUnknown() {
		return false
	}
	var decoded map[string]any
	if err := json.Unmarshal([]byte(configured.ValueString()), &decoded); err != nil {
		return false
	}
	if len(decoded) == 0 && len(payload) == 0 {
		return true
	}
	return reflect.DeepEqual(decoded, payload)
}

// UpgradeState drops the routing attributes from a state that an earlier
// version stored (channelStateUpgraders).
func (r *WebhookChannelResource) UpgradeState(context.Context) map[int64]resource.StateUpgrader {
	return channelStateUpgraders()
}
