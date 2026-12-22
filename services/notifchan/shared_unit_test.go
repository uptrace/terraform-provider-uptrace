package notifchan

import (
	"context"
	"encoding/json"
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

type testChannelModel struct {
	projectID types.String
	id        types.String
	name      types.String
}

// --- channelRequest / channelResponse ---

func TestChannelRequest_toAPIKeepsEveryKey(t *testing.T) {
	body := &channelRequest{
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

func testChannelCRUD(t *testing.T) channelCRUD[testChannelModel] {
	t.Helper()

	return channelCRUD[testChannelModel]{
		TypeName: "test_channel",
		ProjectID: func(m *testChannelModel) types.String {
			return m.projectID
		},
		ID: func(m *testChannelModel) types.String {
			return m.id
		},
		Name: func(m *testChannelModel) types.String {
			return m.name
		},
		Build: func(context.Context, *testChannelModel) (*channelRequest, diag.Diagnostics) {
			t.Fatalf("Build should not be called when project_id parsing fails")
			return nil, nil
		},
		Apply: func(context.Context, *channelResponse, *testChannelModel) diag.Diagnostics {
			t.Fatalf("Apply should not be called when project_id parsing fails")
			return nil
		},
	}
}

func TestChannelCreate_rejectsProjectIDOutsideUint32(t *testing.T) {
	diags := channelCreate(context.Background(), nil, &testChannelModel{
		projectID: types.StringValue("4294967296"),
		name:      types.StringValue("test"),
	}, testChannelCRUD(t))

	require.True(t, diags.HasError())
	require.Contains(t, diags.Errors()[0].Summary(), "invalid project_id")
}

func TestChannelRead_rejectsProjectIDOutsideUint32(t *testing.T) {
	removeResource, diags := channelRead(context.Background(), nil, &testChannelModel{
		projectID: types.StringValue("4294967296"),
		id:        types.StringValue("1"),
		name:      types.StringValue("test"),
	}, testChannelCRUD(t))

	require.False(t, removeResource)
	require.True(t, diags.HasError())
	require.Contains(t, diags.Errors()[0].Summary(), "invalid project_id")
}

func TestChannelUpdate_rejectsProjectIDOutsideUint32(t *testing.T) {
	diags := channelUpdate(context.Background(), nil, &testChannelModel{
		projectID: types.StringValue("4294967296"),
		id:        types.StringValue("1"),
		name:      types.StringValue("test"),
	}, testChannelCRUD(t))

	require.True(t, diags.HasError())
	require.Contains(t, diags.Errors()[0].Summary(), "invalid project_id")
}

func TestChannelDelete_rejectsProjectIDOutsideUint32(t *testing.T) {
	diags := channelDelete(context.Background(), nil, &testChannelModel{
		projectID: types.StringValue("4294967296"),
		id:        types.StringValue("1"),
		name:      types.StringValue("test"),
	}, testChannelCRUD(t))

	require.True(t, diags.HasError())
	require.Contains(t, diags.Errors()[0].Summary(), "invalid project_id")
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
