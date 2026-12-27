package notifchan

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/stretchr/testify/require"

	"github.com/uptrace/terraform/api"
)

// --- builder ---

func TestBuildWebhookRequest_withPayload(t *testing.T) {
	m := &webhookChannelModel{
		Name:    types.StringValue("acc"),
		URL:     types.StringValue("https://example.com/hook"),
		Payload: types.StringValue(`{"source":"uptrace","severity":"high"}`),
	}
	body, diags := buildWebhookRequest(context.Background(), m)
	require.False(t, diags.HasError(), "unexpected errors: %v", diags)

	p, ok := body.Params.(api.WebhookParams)
	require.True(t, ok)
	require.Equal(t, "https://example.com/hook", p.URL)
	require.Equal(t, map[string]any{"source": "uptrace", "severity": "high"}, p.Payload)
}

func TestBuildWebhookRequest_invalidPayload(t *testing.T) {
	m := &webhookChannelModel{
		Name:    types.StringValue("acc"),
		URL:     types.StringValue("https://example.com/hook"),
		Payload: types.StringValue(`not-json`),
	}
	_, diags := buildWebhookRequest(context.Background(), m)
	require.True(t, diags.HasError(), "invalid JSON payload must emit a diagnostic")
}

func TestBuildWebhookRequest_sendsTheAuthAndHideURL(t *testing.T) {
	for _, tc := range []struct {
		name  string
		model webhookChannelModel
		want  string
	}{
		{
			"nothing set",
			webhookChannelModel{},
			`{"url": "https://example.com/hook", "payload": null}`,
		},
		{
			"bearer and a hidden URL",
			webhookChannelModel{
				AuthMethod: types.StringValue("bearer"), Token: types.StringValue("t"), HideURL: types.BoolValue(true),
			},
			`{"url": "https://example.com/hook", "payload": null, "authMethod": "bearer", "token": "t", "hideUrl": true}`,
		},
		{
			"basic auth",
			webhookChannelModel{
				AuthMethod: types.StringValue("basic_auth"), Username: types.StringValue("u"), Password: types.StringValue("p"),
			},
			`{"url": "https://example.com/hook", "payload": null, "authMethod": "basic_auth", "username": "u", "password": "p"}`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tc.model.Name = types.StringValue("acc")
			tc.model.URL = types.StringValue("https://example.com/hook")
			body, diags := buildWebhookRequest(context.Background(), &tc.model)
			require.False(t, diags.HasError(), "unexpected errors: %v", diags)
			raw, err := json.Marshal(body.Params)
			require.NoError(t, err)
			require.JSONEq(t, tc.want, string(raw))
		})
	}
}

// --- apply ---

// The state after a read is what a plan compares the configuration with. A setting that a held
// channel does not state stays null, so an upgrade of the provider plans no change (ADR-0466), and
// an import shows it.
func TestApplyWebhookToModel_authAndHideURL(t *testing.T) {
	const mask = "\u2022\u2022\u2022\u2022\u2022\u2022"
	for _, tc := range []struct {
		name  string
		serve api.WebhookParams
		prior webhookChannelModel
		want  webhookChannelModel
	}{
		{
			"the defaults leave an unset configuration null",
			api.WebhookParams{HTTPAuth: api.HTTPAuth{AuthMethod: api.HTTPAuthMethodNone}},
			webhookChannelModel{},
			webhookChannelModel{},
		},
		{
			"the defaults keep the configured spelling",
			api.WebhookParams{HTTPAuth: api.HTTPAuth{AuthMethod: api.HTTPAuthMethodNone}},
			webhookChannelModel{AuthMethod: types.StringValue("none"), HideURL: types.BoolValue(false)},
			webhookChannelModel{AuthMethod: types.StringValue("none"), HideURL: types.BoolValue(false)},
		},
		{
			"a held channel leaves the settings it does not state to the server",
			api.WebhookParams{HTTPAuth: api.HTTPAuth{AuthMethod: api.HTTPAuthMethodBasicAuth, Username: "u", Password: mask}, HideURL: true},
			webhookChannelModel{Name: types.StringValue("acc")},
			webhookChannelModel{},
		},
		{
			"settings made in the UI show for a held channel that states them",
			api.WebhookParams{HTTPAuth: api.HTTPAuth{AuthMethod: api.HTTPAuthMethodBasicAuth, Username: "u", Password: mask}, HideURL: true},
			webhookChannelModel{
				Name: types.StringValue("acc"), AuthMethod: types.StringValue("none"), HideURL: types.BoolValue(false),
			},
			webhookChannelModel{
				AuthMethod: types.StringValue("basic_auth"), Username: types.StringValue("u"), HideURL: types.BoolValue(true),
			},
		},
		{
			"an import shows the settings made in the UI",
			api.WebhookParams{HTTPAuth: api.HTTPAuth{AuthMethod: api.HTTPAuthMethodBearer, Token: mask}, HideURL: true},
			webhookChannelModel{},
			webhookChannelModel{AuthMethod: types.StringValue("bearer"), HideURL: types.BoolValue(true)},
		},
		{
			"a masked secret keeps the configured one",
			api.WebhookParams{HTTPAuth: api.HTTPAuth{AuthMethod: api.HTTPAuthMethodBasicAuth, Username: "u", Password: mask}},
			webhookChannelModel{
				AuthMethod: types.StringValue("basic_auth"), Username: types.StringValue("u"), Password: types.StringValue("p"),
			},
			webhookChannelModel{
				AuthMethod: types.StringValue("basic_auth"), Username: types.StringValue("u"), Password: types.StringValue("p"),
			},
		},
		{
			"settings removed in the UI show",
			api.WebhookParams{HTTPAuth: api.HTTPAuth{AuthMethod: api.HTTPAuthMethodNone}},
			webhookChannelModel{AuthMethod: types.StringValue("bearer"), Token: types.StringValue("t"), HideURL: types.BoolValue(true)},
			webhookChannelModel{AuthMethod: types.StringValue("none"), Token: types.StringValue("t"), HideURL: types.BoolValue(false)},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tc.serve.URL = "https://example.com/hook"
			if tc.serve.HideURL {
				tc.serve.URL = mask
			}
			raw, err := json.Marshal(tc.serve)
			require.NoError(t, err)

			dst := tc.prior
			dst.URL = types.StringValue("https://example.com/hook")
			diags := applyWebhookToModel(context.Background(), &channelResponse{Type: "webhook", Params: raw}, &dst)
			require.False(t, diags.HasError(), "unexpected errors: %v", diags)

			require.Equal(t, "https://example.com/hook", dst.URL.ValueString())
			require.Equal(t, tc.want.HideURL, dst.HideURL)
			require.Equal(t, tc.want.AuthMethod, dst.AuthMethod)
			require.Equal(t, tc.want.Username, dst.Username)
			require.Equal(t, tc.want.Password, dst.Password)
			require.Equal(t, tc.want.Token, dst.Token)
		})
	}
}

// An update sends back the stored settings that the plan does not state, and no others.
func TestKeepUnstatedWebhookParams(t *testing.T) {
	const (
		url  = "https://example.com/hook"
		mask = "\u2022\u2022\u2022\u2022\u2022\u2022"
	)
	for _, tc := range []struct {
		name   string
		stored string
		plan   webhookChannelModel
		want   string
	}{
		{
			"unstated settings go back as they are stored",
			`{"url": "` + mask + `", "hideUrl": true, "authMethod": "bearer", "token": "` + mask + `", "payload": ["ops", "oncall"]}`,
			webhookChannelModel{},
			`{"url": "` + url + `", "hideUrl": true, "authMethod": "bearer", "token": "` + mask + `", "payload": ["ops", "oncall"]}`,
		},
		{
			"stated settings replace the stored ones",
			`{"url": "` + mask + `", "hideUrl": true, "authMethod": "bearer", "token": "` + mask + `", "payload": "text"}`,
			webhookChannelModel{
				HideURL: types.BoolValue(false), AuthMethod: types.StringValue("none"), Payload: types.StringValue(`{"k": "v"}`),
			},
			`{"url": "` + url + `", "authMethod": "none", "payload": {"k": "v"}}`,
		},
		{
			"an object payload goes, because the state held it and the plan shows its removal",
			`{"url": "` + url + `", "authMethod": "none", "payload": {"k": "v"}}`,
			webhookChannelModel{},
			`{"url": "` + url + `", "authMethod": "none", "payload": null}`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tc.plan.Name = types.StringValue("acc")
			tc.plan.URL = types.StringValue(url)
			body, diags := buildWebhookRequest(context.Background(), &tc.plan)
			require.False(t, diags.HasError(), "unexpected errors: %v", diags)
			require.NoError(t, keepUnstatedWebhookParams(
				&channelResponse{Type: "webhook", Params: json.RawMessage(tc.stored)}, &tc.plan, body))
			raw, err := json.Marshal(body.Params)
			require.NoError(t, err)
			require.JSONEq(t, tc.want, string(raw))
		})
	}
}

// When the user did not set a payload, state must stay null even if the
// backend echoes an empty object — otherwise plan-after-apply produces
// "inconsistent result" errors.
func TestApplyWebhookToModel_emptyPayloadStaysNull(t *testing.T) {
	raw, _ := json.Marshal(api.WebhookParams{
		URL:     "https://example.com/hook",
		Payload: map[string]any{},
	})
	ch := &channelResponse{
		BaseNotificationChannel: api.BaseNotificationChannel{ID: 7, Name: "c", Status: api.NotificationChannelStatusDelivering},
		Type:                    "webhook",
		Params:                  raw,
	}
	dst := &webhookChannelModel{
		URL:     types.StringValue("https://example.com/hook"),
		Payload: types.StringNull(),
	}
	diags := applyWebhookToModel(context.Background(), ch, dst)
	require.False(t, diags.HasError(), "unexpected errors: %v", diags)
	require.True(t, dst.Payload.IsNull(), "empty server payload must leave state null")
}

func TestApplyWebhookToModel_payloadRoundTrip(t *testing.T) {
	raw, _ := json.Marshal(api.WebhookParams{
		URL:     "https://example.com/hook",
		Payload: map[string]any{"source": "uptrace"},
	})
	ch := &channelResponse{
		BaseNotificationChannel: api.BaseNotificationChannel{ID: 7, Name: "c", Status: api.NotificationChannelStatusDelivering},
		Type:                    "webhook",
		Params:                  raw,
	}
	dst := &webhookChannelModel{URL: types.StringValue("https://example.com/hook")}
	diags := applyWebhookToModel(context.Background(), ch, dst)
	require.False(t, diags.HasError())
	require.False(t, dst.Payload.IsNull())
	// Decoded JSON must be a valid object containing the round-tripped key.
	var out map[string]any
	require.NoError(t, json.Unmarshal([]byte(dst.Payload.ValueString()), &out))
	require.Equal(t, "uptrace", out["source"])
}

// The server stores the payload as JSON and echoes it, so the configured
// string stays in state while the two decode to the same value, an empty
// object included; a plan then shows what the configuration says, as the
// configured spelling of a monitor query does. A different value is taken.
func TestApplyWebhookToModel_equivalentPayloadKeepsTheConfiguredString(t *testing.T) {
	respond := func(t *testing.T, payload map[string]any) *channelResponse {
		t.Helper()
		raw, err := json.Marshal(api.WebhookParams{URL: "https://example.com/hook", Payload: payload})
		require.NoError(t, err)
		return &channelResponse{
			BaseNotificationChannel: api.BaseNotificationChannel{ID: 7, Name: "c", Status: api.NotificationChannelStatusDelivering},
			Type:                    "webhook",
			Params:                  raw,
		}
	}
	apply := func(t *testing.T, configured string, payload map[string]any) types.String {
		t.Helper()
		dst := &webhookChannelModel{URL: types.StringValue("https://example.com/hook"), Payload: types.StringValue(configured)}
		diags := applyWebhookToModel(context.Background(), respond(t, payload), dst)
		require.False(t, diags.HasError(), "unexpected errors: %v", diags)
		return dst.Payload
	}

	t.Run("an empty object stays the configured string", func(t *testing.T) {
		require.Equal(t, types.StringValue("{}"), apply(t, "{}", map[string]any{}))
	})
	t.Run("a formatted object stays the configured string", func(t *testing.T) {
		configured := "{\n  \"source\": \"uptrace\"\n}"
		require.Equal(t, types.StringValue(configured), apply(t, configured, map[string]any{"source": "uptrace"}))
	})
	t.Run("a different object replaces the configured string", func(t *testing.T) {
		got := apply(t, `{"source":"uptrace"}`, map[string]any{"source": "other"})
		var out map[string]any
		require.NoError(t, json.Unmarshal([]byte(got.ValueString()), &out))
		require.Equal(t, "other", out["source"])
	})
}

// --- jsonObjectValidator ---

func TestJSONObjectValidator_ValidateString(t *testing.T) {
	tests := []struct {
		name    string
		value   types.String
		wantErr bool
	}{
		{"null ok", types.StringNull(), false},
		{"unknown ok", types.StringUnknown(), false},
		{"valid object ok", types.StringValue(`{"k":"v"}`), false},
		{"array rejected", types.StringValue(`[1,2]`), true},
		{"scalar rejected", types.StringValue(`"str"`), true},
		{"malformed rejected", types.StringValue(`{not json`), true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			req := validator.StringRequest{
				Path:        path.Root("payload"),
				ConfigValue: tc.value,
			}
			resp := &validator.StringResponse{}
			jsonObjectValidator{}.ValidateString(context.Background(), req, resp)
			require.Equal(t, tc.wantErr, resp.Diagnostics.HasError())
		})
	}
}
