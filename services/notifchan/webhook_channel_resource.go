package notifchan

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/uptrace/terraform/api"
	"github.com/uptrace/terraform/tfutil"
)

type webhookChannelModel struct {
	channelModel
	httpAuthModel

	URL     types.String `tfsdk:"url"`
	HideURL types.Bool   `tfsdk:"hide_url"`
	Payload types.String `tfsdk:"payload"`
}

var webhookKind = kind[webhookChannelModel, api.WebhookParams]{
	name:         "webhook",
	description:  "Manages an Uptrace Webhook notification channel.",
	attributes:   webhookAttributes,
	toAPI:        webhookToAPI,
	fromAPI:      webhookFromAPI,
	validate:     (*webhookChannelModel).validateHTTPAuth,
	keepUnstated: keepUnstatedWebhookParams,
}

func webhookAttributes() map[string]schema.Attribute {
	attrs := map[string]schema.Attribute{
		"url": schema.StringAttribute{
			Required:    true,
			Sensitive:   true,
			Description: "Webhook URL.",
		},
		"hide_url": schema.BoolAttribute{
			Optional: true,
			Description: "Treat the URL as a credential, for an endpoint that keeps a token in the URL. " +
				"The server then shows a mask in place of the URL to everyone who can read the channel. " +
				"Omitted leaves the setting of the channel to the server; false shows the URL.",
		},
		"payload": schema.StringAttribute{
			Optional:    true,
			Description: "Optional JSON object sent as the webhook payload. Use jsonencode() to construct.",
			Validators: []validator.String{
				jsonObjectValidator{},
			},
		},
	}
	addHTTPAuthAttributes(attrs,
		"Omitted leaves the authentication of the channel to the server; none removes it.")
	return attrs
}

func webhookToAPI(_ context.Context, m *webhookChannelModel) (api.WebhookParams, diag.Diagnostics) {
	var diags diag.Diagnostics

	// It stays a nil any when payload is unset, which the wire carries as null.
	var payload any
	if !m.Payload.IsNull() && !m.Payload.IsUnknown() {
		var object map[string]any
		if err := json.Unmarshal([]byte(m.Payload.ValueString()), &object); err != nil {
			diags.AddError("invalid webhook payload", err.Error())
			return api.WebhookParams{}, diags
		}
		payload = object
	}

	// The server replaces the params with these, so a param this literal left out
	// would be cleared without a trace in the plan. The mark fails the lint when
	// the contract gains one.
	//exhaustruct:enforce
	return api.WebhookParams{
		HTTPAuth: m.httpAuth(),
		URL:      m.URL.ValueString(),
		HideURL:  m.HideURL.ValueBool(),
		Payload:  payload,
	}, diags
}

// keepUnstatedWebhookParams sends back the stored settings that the plan leaves
// to the server: hide_url and the authentication when they are unset, and a
// payload that is no object, which the payload attribute cannot state. The
// server answers a mask in place of a secret, and takes the mask back as the
// secret it stores while the URL stays the same. For another URL it refuses the
// mask, so the plan fails until the configuration states the authentication. It
// implements ADR-0466.
func keepUnstatedWebhookParams(stored *api.WebhookParams, plan *webhookChannelModel, params *api.WebhookParams) {
	if plan.AuthMethod.IsNull() {
		params.HTTPAuth = stored.HTTPAuth
	}
	if plan.HideURL.IsNull() {
		params.HideURL = stored.HideURL
	}
	// Read puts any other object into the state, so the plan shows its removal.
	if object, _ := stored.Payload.(map[string]any); plan.Payload.IsNull() && len(object) == 0 {
		params.Payload = stored.Payload
	}
}

func webhookFromAPI(p *api.WebhookParams, m *webhookChannelModel) diag.Diagnostics {
	var diags diag.Diagnostics
	m.URL = tfutil.PreserveIfEmpty(p.URL, m.URL)
	// A null hide_url or auth_method of a held channel leaves the setting to the
	// server, so it stays null and the plan shows no change (ADR-0466). An import
	// shows what the server holds, and a default stays null there too.
	if !m.HideURL.IsNull() || m.imported() && p.HideURL {
		m.HideURL = types.BoolValue(p.HideURL)
	}
	if !m.AuthMethod.IsNull() || m.imported() {
		m.applyHTTPAuth(p.HTTPAuth)
	}
	// The contract states no type for the payload, so it decodes as any: an
	// object is a map, and null is nil.
	payload, _ := p.Payload.(map[string]any)
	if payloadEquivalent(m.Payload, payload) {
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
			m.Payload = types.StringValue(string(buf))
		}
	} else {
		m.Payload = types.StringNull()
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
