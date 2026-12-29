package notifchan

import (
	"context"
	"encoding/json"
	"reflect"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
	"github.com/stretchr/testify/require"

	"github.com/uptrace/terraform/api"
)

type testChannelModel struct{ channelModel }

// --- channelRequest / channelResponse ---

func TestChannelRequest_toAPIKeepsEveryKey(t *testing.T) {
	body := channelRequest[api.TelegramParams]{
		Name:      "tg",
		RateLimit: &api.NotificationChannelRateLimit{Mode: api.NotificationChannelRateLimitModeDefault},
		Type:      "telegram",
		Params:    api.TelegramParams{ChatID: -100},
	}

	req, err := body.toAPI()
	require.NoError(t, err)

	b, err := json.Marshal(req)
	require.NoError(t, err)
	var got map[string]any
	require.NoError(t, json.Unmarshal(b, &got))
	require.Equal(t, "telegram", got["type"])
	require.Equal(t, "tg", got["name"])
	require.Equal(t, map[string]any{"mode": "default"}, got["rateLimit"],
		"the default mode must be sent, so a removed rate_limit resets the channel")
	require.Equal(t, map[string]any{"chatId": float64(-100)}, got["params"])
}

func TestChannelFromAPI_decodesBaseTypeAndParams(t *testing.T) {
	var ch api.NotificationChannel
	require.NoError(t, json.Unmarshal([]byte(`{
		"id": 9, "projectId": 1, "name": "tg", "status": "delivering", "pausedUntil": 0,
		"error": "", "type": "telegram", "params": {"chatId": -100}
	}`), &ch))

	resp, err := channelFromAPI(&ch)
	require.NoError(t, err)
	require.Equal(t, uint64(9), resp.ID)
	require.Equal(t, "telegram", resp.Type)

	var p api.TelegramParams
	require.NoError(t, json.Unmarshal(resp.Params, &p))
	require.Equal(t, int64(-100), p.ChatID)
}

// applyServed runs the read mapping of a kind on the params that a server answers, as JSON.
func applyServed[M, P any, PM modelPtr[M]](t *testing.T, k *kind[M, P], params any, m *M) diag.Diagnostics {
	t.Helper()
	raw, err := json.Marshal(map[string]any{
		"id": 7, "name": "c", "status": "delivering", "type": k.name, "params": params,
	})
	require.NoError(t, err)
	var ch api.NotificationChannel
	require.NoError(t, json.Unmarshal(raw, &ch))
	return (&channelResource[M, P, PM]{kind: k}).apply(context.Background(), &ch, m)
}

// --- rejectChannelType ---

func TestRejectChannelType_mismatch(t *testing.T) {
	ch := &channelResponse{BaseNotificationChannel: api.BaseNotificationChannel{ID: 1}, Type: "slack"}
	var diags diag.Diagnostics
	rejectChannelType("webhook", ch, &diags)
	require.True(t, diags.HasError())
}

func TestRejectChannelType_match(t *testing.T) {
	ch := &channelResponse{BaseNotificationChannel: api.BaseNotificationChannel{ID: 1}, Type: "slack"}
	var diags diag.Diagnostics
	rejectChannelType("slack", ch, &diags)
	require.False(t, diags.HasError())
}

// kindParams is what a channel type sends and reads, with its types erased.
type kindParams struct {
	name    string
	toAPI   func() (*api.NotificationChannelRequest, error)
	fromAPI func(*api.NotificationChannel) diag.Diagnostics
	params  reflect.Type
}

func paramsOf[M, P any, PM modelPtr[M]](k *kind[M, P]) kindParams {
	return kindParams{
		name: k.name,
		toAPI: func() (*api.NotificationChannelRequest, error) {
			return channelRequest[P]{Name: "c", Type: k.name}.toAPI()
		},
		fromAPI: func(ch *api.NotificationChannel) diag.Diagnostics {
			return (&channelResource[M, P, PM]{kind: k}).apply(context.Background(), ch, new(M))
		},
		params: reflect.TypeFor[P](),
	}
}

// The name of a kind picks the member of the API's unions, and nothing but this test holds it to
// the params type that the kind builds. A mismatch would drop the params in the conversion.
func TestKind_nameSelectsItsParams(t *testing.T) {
	kinds := []kindParams{
		paramsOf(&alertmanagerKind), paramsOf(&emailKind), paramsOf(&googleChatKind), paramsOf(&incidentioKind),
		paramsOf(&mattermostKind), paramsOf(&opsgenieKind), paramsOf(&pagerdutyKind), paramsOf(&pushoverKind),
		paramsOf(&servicenowKind), paramsOf(&slackKind), paramsOf(&teamsKind), paramsOf(&telegramKind),
		paramsOf(&webhookKind),
	}
	require.Len(t, kinds, len(Registration{}.Resources()), "a registered kind is missing here")

	// memberOf returns the params type of the one member that a decoded union holds.
	memberOf := func(t *testing.T, union any) reflect.Type {
		t.Helper()
		var members []reflect.Type
		value := reflect.ValueOf(union).Elem()
		for i := range value.NumField() {
			if field := value.Field(i); field.Kind() == reflect.Pointer && !field.IsNil() {
				members = append(members, field.Elem().FieldByName("Params").Type())
			}
		}
		require.Len(t, members, 1)
		return members[0]
	}

	for _, k := range kinds {
		t.Run(k.name, func(t *testing.T) {
			req, err := k.toAPI()
			require.NoError(t, err)
			require.Equal(t, k.params, memberOf(t, req))

			var ch api.NotificationChannel
			require.NoError(t, json.Unmarshal(
				[]byte(`{"id": 9, "name": "c", "status": "delivering", "type": "`+k.name+`", "params": {}}`), &ch))
			require.Equal(t, k.params, memberOf(t, &ch))
			require.Empty(t, k.fromAPI(&ch))
		})
	}
}

func testChannelResource(t *testing.T) *channelResource[testChannelModel, api.TelegramParams, *testChannelModel] {
	t.Helper()

	return &channelResource[testChannelModel, api.TelegramParams, *testChannelModel]{
		kind: &kind[testChannelModel, api.TelegramParams]{
			name: "test",
			toAPI: func(context.Context, *testChannelModel) (api.TelegramParams, diag.Diagnostics) {
				t.Fatalf("toAPI should not be called when project_id parsing fails")
				return api.TelegramParams{}, nil
			},
			fromAPI: func(*api.TelegramParams, *testChannelModel) diag.Diagnostics {
				t.Fatalf("fromAPI should not be called when project_id parsing fails")
				return nil
			},
		},
	}
}

func TestChannelResource_rejectsProjectIDOutsideUint32(t *testing.T) {
	ctx := context.Background()
	r := testChannelResource(t)
	for name, call := range map[string]func(*testChannelModel) diag.Diagnostics{
		"create": func(m *testChannelModel) diag.Diagnostics { return r.create(ctx, m) },
		"read": func(m *testChannelModel) diag.Diagnostics {
			gone, diags := r.read(ctx, m)
			require.False(t, gone)
			return diags
		},
		"update": func(m *testChannelModel) diag.Diagnostics { return r.update(ctx, m) },
		"delete": func(m *testChannelModel) diag.Diagnostics { return r.delete(ctx, m.channel()) },
	} {
		t.Run(name, func(t *testing.T) {
			diags := call(&testChannelModel{channelModel{
				ProjectID: types.StringValue("4294967296"),
				ID:        types.StringValue("1"),
				Name:      types.StringValue("test"),
			}})
			require.True(t, diags.HasError())
			require.Contains(t, diags.Errors()[0].Summary(), "invalid project_id")
		})
	}
}

// --- rate_limit ---

func TestBuildRateLimit_nullSendsTheDefault(t *testing.T) {
	got, diags := buildRateLimit(context.Background(), types.ObjectNull(rateLimitAttrTypes))
	require.False(t, diags.HasError(), "unexpected errors: %v", diags)
	require.Equal(t, &api.NotificationChannelRateLimit{Mode: api.NotificationChannelRateLimitModeDefault}, got,
		"a configuration without rate_limit brings the channel back to the default")
}

func TestRateLimit_roundTrip(t *testing.T) {
	ctx := context.Background()
	for _, served := range []api.NotificationChannelRateLimit{
		{Mode: api.NotificationChannelRateLimitModeCustom, PerHour: 600, Burst: 50},
		{Mode: api.NotificationChannelRateLimitModeOff},
	} {
		var state types.Object
		diags := applyRateLimit(ctx, served, &state)
		require.False(t, diags.HasError(), "unexpected errors: %v", diags)
		require.False(t, state.IsNull(), "mode %q is stated in the configuration", served.Mode)

		sent, diags := buildRateLimit(ctx, state)
		require.False(t, diags.HasError(), "unexpected errors: %v", diags)
		require.Equal(t, &served, sent)
	}
}

func TestApplyRateLimit_defaultIsNull(t *testing.T) {
	state := types.ObjectValueMust(rateLimitAttrTypes, map[string]attr.Value{
		"mode": types.StringValue("off"), "per_hour": types.Int64Null(), "burst": types.Int64Null(),
	})
	diags := applyRateLimit(context.Background(),
		api.NotificationChannelRateLimit{Mode: api.NotificationChannelRateLimitModeDefault}, &state)
	require.False(t, diags.HasError(), "unexpected errors: %v", diags)
	require.True(t, state.IsNull(), "the default is the absence of rate_limit")
}

func TestRateLimitValidator(t *testing.T) {
	value := func(mode string, perHour, burst types.Int64) types.Object {
		return types.ObjectValueMust(rateLimitAttrTypes, map[string]attr.Value{
			"mode": types.StringValue(mode), "per_hour": perHour, "burst": burst,
		})
	}
	tests := []struct {
		name  string
		value types.Object
		paths []path.Path
	}{
		{"a complete custom limit", value("custom", types.Int64Value(600), types.Int64Value(50)), nil},
		{"off alone", value("off", types.Int64Null(), types.Int64Null()), nil},
		{
			"custom without burst",
			value("custom", types.Int64Value(600), types.Int64Null()),
			[]path.Path{path.Root("rate_limit").AtName("burst")},
		},
		{
			"custom without either",
			value("custom", types.Int64Null(), types.Int64Null()),
			[]path.Path{path.Root("rate_limit").AtName("per_hour"), path.Root("rate_limit").AtName("burst")},
		},
		{
			"off with per_hour",
			value("off", types.Int64Value(600), types.Int64Null()),
			[]path.Path{path.Root("rate_limit").AtName("per_hour")},
		},
		{
			"an unknown per_hour waits for apply",
			value("custom", types.Int64Unknown(), types.Int64Value(50)),
			nil,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			resp := new(validator.ObjectResponse)
			rateLimitValidator{}.ValidateObject(context.Background(), validator.ObjectRequest{
				Path: path.Root("rate_limit"), ConfigValue: tc.value,
			}, resp)
			var got []path.Path
			for _, d := range resp.Diagnostics.Errors() {
				if d, ok := d.(diag.DiagnosticWithPath); ok {
					got = append(got, d.Path())
				}
			}
			require.ElementsMatch(t, tc.paths, got)
		})
	}
}

// --- UpgradeState ---

// A state that v0.4.0 stored holds the routing attributes, which version 1
// removed. Every channel resource drops them, and the rest of the state reads
// under the current schema as it was, so a configuration that only removes the
// routing attributes plans no change (terraform:TC-2).
func TestUpgradeState_dropsTheRoutingAttributes(t *testing.T) {
	ctx := context.Background()
	for _, newResource := range (Registration{}).Resources() {
		r := newResource()
		var meta resource.MetadataResponse
		r.Metadata(ctx, resource.MetadataRequest{ProviderTypeName: "uptrace"}, &meta)
		t.Run(meta.TypeName, func(t *testing.T) {
			var schemaResp resource.SchemaResponse
			r.Schema(ctx, resource.SchemaRequest{}, &schemaResp)
			require.Equal(t, int64(1), schemaResp.Schema.Version)

			stored := map[string]any{}
			for name := range schemaResp.Schema.Attributes {
				stored[name] = nil
			}
			stored["id"] = "7"
			stored["project_id"] = "1"
			stored["name"] = "ops"
			stored["match_all"] = false
			stored["condition"] = "alert.priority == 'high'"
			stored["priorities"] = []string{"high"}
			stored["monitor_ids"] = []string{"3"}
			raw, err := json.Marshal(stored)
			require.NoError(t, err)

			upgrader := r.(resource.ResourceWithUpgradeState).UpgradeState(ctx)[0]
			var resp resource.UpgradeStateResponse
			upgrader.StateUpgrader(ctx, resource.UpgradeStateRequest{
				RawState: &tfprotov6.RawState{JSON: raw},
			}, &resp)
			require.False(t, resp.Diagnostics.HasError(), "unexpected errors: %v", resp.Diagnostics)

			// The framework reads the upgraded state strictly, so a routing
			// attribute left in it would fail here.
			got, err := resp.DynamicValue.Unmarshal(schemaResp.Schema.Type().TerraformType(ctx))
			require.NoError(t, err)
			var attrs map[string]tftypes.Value
			require.NoError(t, got.As(&attrs))
			var name string
			require.NoError(t, attrs["name"].As(&name))
			require.Equal(t, "ops", name)
		})
	}
}
