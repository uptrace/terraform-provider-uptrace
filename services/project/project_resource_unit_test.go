package project

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/stretchr/testify/require"
	str2duration "github.com/xhit/go-str2duration/v2"

	"github.com/uptrace/terraform/api"
	"github.com/uptrace/terraform/client"
)

// durationMs parses a duration string with the same library the resource
// uses and returns it as whole milliseconds — the wire representation the
// server expects.
func durationMs(t *testing.T, s string) int64 {
	t.Helper()
	d, err := str2duration.ParseDuration(s)
	require.NoError(t, err)
	return d.Milliseconds()
}

func projectResourceTestSchema(t *testing.T) resource.SchemaResponse {
	t.Helper()

	var resp resource.SchemaResponse
	(&ProjectResource{}).Schema(context.Background(), resource.SchemaRequest{}, &resp)
	require.False(t, resp.Diagnostics.HasError())

	return resp
}

func projectResourceTestState(t *testing.T, m projectModel) tfsdk.State {
	t.Helper()
	// The zero List has no element type, which the schema refuses.
	m.HAReplicaLabels = types.ListNull(types.StringType)

	schemaResp := projectResourceTestSchema(t)
	state := tfsdk.State{Schema: schemaResp.Schema}
	diags := state.Set(context.Background(), &m)
	require.False(t, diags.HasError())

	return state
}

func projectResourceTestPlan(t *testing.T, m projectModel) tfsdk.Plan {
	t.Helper()
	m.HAReplicaLabels = types.ListNull(types.StringType)

	schemaResp := projectResourceTestSchema(t)
	plan := tfsdk.Plan{Schema: schemaResp.Schema}
	diags := plan.Set(context.Background(), &m)
	require.False(t, diags.HasError())

	return plan
}

func TestProjectToModel_fullPayload(t *testing.T) {
	p := &api.Project{ProjectWithPerms: api.ProjectWithPerms{ProjectSummary: api.ProjectSummary{
		ID:                       7,
		OrgID:                    42,
		Name:                     "api",
		GroupByEnv:               true,
		GroupFuncsByService:      false,
		SkipMonitorStatusEmails:  true,
		SkipMonitorFailingEmails: true,
		SemconvVersion:           api.SemconvVersionV1330,
		SkipMessageAttrs:         true,
		HaReplicaLabels:          []string{"replica", "cluster"},
	}}}
	var m projectModel

	projectToModel(p, &m)

	require.Equal(t, "7", m.ID.ValueString())
	require.Equal(t, "42", m.OrgID.ValueString())
	require.Equal(t, "api", m.Name.ValueString())
	require.True(t, m.GroupByEnv.ValueBool())
	require.False(t, m.GroupFuncsByService.ValueBool())
	require.Equal(t, "v1.33.0", m.SemconvVersion.ValueString())
	require.True(t, m.SkipMonitorStatusEmails.ValueBool())
	require.False(t, m.SkipMonitorDisabledEmails.ValueBool())
	require.True(t, m.SkipMonitorFailingEmails.ValueBool())
	require.True(t, m.SkipMessageAttrs.ValueBool())
	require.Equal(t, labelList("replica", "cluster"), m.HAReplicaLabels)
}

func labelList(labels ...string) types.List {
	elems := make([]attr.Value, 0, len(labels))
	for _, label := range labels {
		elems = append(elems, types.StringValue(label))
	}
	return types.ListValueMust(types.StringType, elems)
}

// The server answers null or [] for a project that names no label. A null in the state would
// differ from a configured [] and fail its apply.
func TestProjectToModel_noReplicaLabelsIsAnEmptyList(t *testing.T) {
	for _, labels := range [][]string{nil, {}} {
		var m projectModel
		projectToModel(&api.Project{ProjectWithPerms: api.ProjectWithPerms{ProjectSummary: api.ProjectSummary{
			HaReplicaLabels: labels,
		}}}, &m)
		require.Equal(t, labelList(), m.HAReplicaLabels)
	}
}

// The server keeps the stored setting for an absent key, so the off value of each of the two
// settings must reach the wire, and a value the plan does not know must not.
func TestProjectRequestFields_sendsTheOffValueOfAKeptSetting(t *testing.T) {
	for _, tc := range []struct {
		name string
		skip types.Bool
		list types.List
		want string
	}{
		{
			"on", types.BoolValue(true), labelList("replica", "cluster"),
			`{"name": "api", "skipMessageAttrs": true, "haReplicaLabels": ["replica", "cluster"]}`,
		},
		{
			"off", types.BoolValue(false), labelList(),
			`{"name": "api", "skipMessageAttrs": false, "haReplicaLabels": []}`,
		},
		{"null", types.BoolNull(), types.ListNull(types.StringType), `{"name": "api"}`},
		{"unknown", types.BoolUnknown(), types.ListUnknown(types.StringType), `{"name": "api"}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body, err := projectRequestFields(&projectModel{
				Name: types.StringValue("api"), SkipMessageAttrs: tc.skip, HAReplicaLabels: tc.list,
			}, nil)
			require.NoError(t, err)
			raw, err := json.Marshal(body)
			require.NoError(t, err)
			require.JSONEq(t, tc.want, string(raw))
		})
	}
}

func TestProjectRequestFields_refusesANullReplicaLabel(t *testing.T) {
	_, err := projectRequestFields(&projectModel{
		Name:            types.StringValue("api"),
		HAReplicaLabels: types.ListValueMust(types.StringType, []attr.Value{types.StringNull()}),
	}, nil)
	require.ErrorContains(t, err, "ha_replica_labels")
}

func TestProjectToModel_retentionAndTimeRangeNotOverwritten(t *testing.T) {
	m := projectModel{
		SpanRetention:   types.StringValue("720h"),
		MetricRetention: types.StringValue("720h"),
		SpanTimeRange:   types.StringValue("24h"),
	}
	apiResp := &api.Project{ProjectWithPerms: api.ProjectWithPerms{ProjectSummary: api.ProjectSummary{
		ID:              1,
		Name:            "api",
		SpanRetention:   1_209_600_000, // 336h — the CE override
		MetricRetention: 1_209_600_000,
		SpanTimeRange:   0,
	}}}

	projectToModel(apiResp, &m)

	require.Equal(t, "720h", m.SpanRetention.ValueString(),
		"retention must not be overwritten by the API response")
	require.Equal(t, "720h", m.MetricRetention.ValueString())
	require.Equal(t, "24h", m.SpanTimeRange.ValueString())
}

func TestProjectRequestFields_retentionConvertedToMillis(t *testing.T) {
	m := &projectModel{
		Name:           types.StringValue("api"),
		SpanRetention:  types.StringValue("30d"), // str2duration-only unit
		EventRetention: types.StringValue("0s"),
	}

	body, err := projectRequestFields(m, nil)
	require.NoError(t, err)

	require.NotNil(t, body.SpanRetention)
	require.Equal(t, durationMs(t, "30d"), *body.SpanRetention)
	// Explicit zero is passed through as the "use default" sentinel.
	require.NotNil(t, body.EventRetention)
	require.Equal(t, int64(0), *body.EventRetention)
	// Unset field is omitted.
	require.Nil(t, body.LogRetention)
}

func TestViewSettingsRequest_timeRangesConvertedToMillis(t *testing.T) {
	body, err := viewSettingsRequest(&projectModel{SpanTimeRange: types.StringValue("24h")})
	require.NoError(t, err)
	require.NotNil(t, body)
	require.NotNil(t, body.SpanTimeRange)
	require.Equal(t, durationMs(t, "24h"), *body.SpanTimeRange)
	require.Nil(t, body.LogTimeRange)
}

func TestViewSettingsRequest_noTimeRangeSendsNoPatch(t *testing.T) {
	body, err := viewSettingsRequest(&projectModel{SpanRetention: types.StringValue("30d")})
	require.NoError(t, err)
	require.Nil(t, body, "a config with no time range must not PATCH the view settings")
}

func TestProjectRequestFields_unsetFieldsAreOmitted(t *testing.T) {
	m := &projectModel{
		Name:       types.StringValue("api"),
		GroupByEnv: types.BoolValue(true),
	}

	body, err := projectRequestFields(m, nil)
	require.NoError(t, err)

	require.Equal(t, "api", body.Name)
	require.NotNil(t, body.GroupByEnv)
	require.True(t, *body.GroupByEnv)
	require.Nil(t, body.GroupFuncsByService)
	require.Nil(t, body.SemconvVersion)
	require.Nil(t, body.SpanRetention)
	require.Nil(t, body.MetricRetention)
}

// A server before the key refuses it, and answers a project without it, which the state then holds
// as false. A server that knows the key keeps its setting for an absent one, so false must reach it
// when the setting was on. It verifies terraform:QS-2.
func TestProjectRequestFields_sendsTheFailingSwitchOnlyWhenOnOrTurnedOff(t *testing.T) {
	var fromOlderServer projectModel
	projectToModel(&api.Project{}, &fromOlderServer)

	on, off := types.BoolValue(true), types.BoolValue(false)
	for _, tc := range []struct {
		name    string
		prior   *projectModel
		planned types.Bool
		want    any // nil: the request has no such key
	}{
		{"on in a create", nil, on, true},
		{"off in a create", nil, off, nil},
		{"null in a create", nil, types.BoolNull(), nil},
		{"unknown in a create", nil, types.BoolUnknown(), nil},
		{"turned on", &projectModel{SkipMonitorFailingEmails: off}, on, true},
		{"kept on", &projectModel{SkipMonitorFailingEmails: on}, on, true},
		{"turned off", &projectModel{SkipMonitorFailingEmails: on}, off, false},
		{"kept off", &projectModel{SkipMonitorFailingEmails: off}, off, nil},
		{
			"kept from the answer of an older server",
			&fromOlderServer, fromOlderServer.SkipMonitorFailingEmails, nil,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body, err := projectRequestFields(&projectModel{
				Name:                     types.StringValue("api"),
				SkipMonitorFailingEmails: tc.planned,
			}, tc.prior)
			require.NoError(t, err)

			raw, err := json.Marshal(body)
			require.NoError(t, err)
			var keys map[string]any
			require.NoError(t, json.Unmarshal(raw, &keys))
			sent, ok := keys["skipMonitorFailingEmails"]
			require.Equal(t, tc.want != nil, ok, "request: %s", raw)
			require.Equal(t, tc.want, sent)
		})
	}
}

// A person can turn the switch on after Terraform read the state, so the plan and the prior state
// both hold false. The apply must end with the planned value: a false that the configuration states
// turns the switch off, and one that it does not state leaves the switch on. A server before the key
// never receives it. It verifies terraform:QS-1 and terraform:QS-2.
func TestProjectUpdate_failingSwitchTurnedOnAfterTheRead(t *testing.T) {
	const key = "skipMonitorFailingEmails"
	unset, off := types.BoolNull(), types.BoolValue(false)
	for _, tc := range []struct {
		name       string
		configured types.Bool
		stored     any // nil: a server before the key
		wantSent   any // nil: the request has no such key
		wantStored any
	}{
		{"unset keeps it on", unset, true, nil, true},
		{"an explicit false turns it off", off, true, false, false},
		{"an explicit false that the server holds", off, false, nil, false},
		{"an explicit false on an older server", off, nil, nil, nil},
		{"unset on an older server", unset, nil, nil, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			project := map[string]any{"id": 21, "orgId": 3, "name": "project"}
			if tc.stored != nil {
				project[key] = tc.stored
			}
			var sent map[string]any
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method == http.MethodPut {
					if err := json.NewDecoder(r.Body).Decode(&sent); err != nil {
						http.Error(w, err.Error(), http.StatusBadRequest)
						return
					}
					project["name"] = sent["name"]
					// An absent key keeps the stored setting.
					if v, ok := sent[key]; ok {
						project[key] = v
					}
				}
				w.Header().Set("Content-Type", "application/json")
				_ = json.NewEncoder(w).Encode(map[string]any{"project": project})
			}))
			t.Cleanup(srv.Close)
			c, err := client.New(srv.URL, "token", "test")
			require.NoError(t, err)

			prior := projectModel{
				ID: types.StringValue("21"), OrgID: types.StringValue("3"),
				Name: types.StringValue("project"), SkipMonitorFailingEmails: off,
			}
			planned := prior
			planned.Name = types.StringValue("renamed")
			configured := planned
			configured.SkipMonitorFailingEmails = tc.configured
			config := projectResourceTestPlan(t, configured)

			state := projectResourceTestState(t, prior)
			resp := resource.UpdateResponse{State: state}
			(&ProjectResource{client: c}).Update(ctx, resource.UpdateRequest{
				Config: tfsdk.Config(config),
				Plan:   projectResourceTestPlan(t, planned),
				State:  state,
			}, &resp)
			require.False(t, resp.Diagnostics.HasError(), "%v", resp.Diagnostics)

			require.Equal(t, "renamed", sent["name"])
			gotSent, ok := sent[key]
			require.Equal(t, tc.wantSent != nil, ok, "request: %v", sent)
			require.Equal(t, tc.wantSent, gotSent)
			require.Equal(t, tc.wantStored, project[key])

			var got projectModel
			require.False(t, resp.State.Get(ctx, &got).HasError())
			require.Equal(t, off, got.SkipMonitorFailingEmails, "the state differs from the plan")
		})
	}
}

func TestProjectRequestFields_semconvEnumIsPassedThrough(t *testing.T) {
	m := &projectModel{
		Name:           types.StringValue("api"),
		SemconvVersion: types.StringValue("v1.25.0"),
	}

	body, err := projectRequestFields(m, nil)
	require.NoError(t, err)

	require.NotNil(t, body.SemconvVersion)
	require.Equal(t, api.SemconvVersionV1250, *body.SemconvVersion)
}

func TestProjectImportState_rejectsInvalidOrgID(t *testing.T) {
	var resp resource.ImportStateResponse

	(&ProjectResource{}).ImportState(context.Background(), resource.ImportStateRequest{ID: "abc:123"}, &resp)

	require.True(t, resp.Diagnostics.HasError())
	require.Contains(t, resp.Diagnostics.Errors()[0].Summary(), "invalid org_id in import ID")
}

func TestProjectRead_rejectsProjectIDOutsideUint32(t *testing.T) {
	ctx := context.Background()
	reqState := projectResourceTestState(t, projectModel{
		ID:    types.StringValue("4294967296"),
		OrgID: types.StringValue("42"),
		Name:  types.StringValue("api"),
	})
	req := resource.ReadRequest{State: reqState}
	resp := resource.ReadResponse{State: reqState}

	(&ProjectResource{}).Read(ctx, req, &resp)

	require.True(t, resp.Diagnostics.HasError())
	require.Contains(t, resp.Diagnostics.Errors()[0].Summary(), "invalid project ID")
}

func TestProjectUpdate_rejectsProjectIDOutsideUint32(t *testing.T) {
	ctx := context.Background()
	reqState := projectResourceTestState(t, projectModel{
		ID:    types.StringValue("4294967296"),
		OrgID: types.StringValue("42"),
		Name:  types.StringValue("api"),
	})
	reqPlan := projectResourceTestPlan(t, projectModel{
		ID:    types.StringValue("4294967296"),
		OrgID: types.StringValue("42"),
		Name:  types.StringValue("api"),
	})
	req := resource.UpdateRequest{State: reqState, Plan: reqPlan}
	resp := resource.UpdateResponse{State: reqState}

	(&ProjectResource{}).Update(ctx, req, &resp)

	require.True(t, resp.Diagnostics.HasError())
	require.Contains(t, resp.Diagnostics.Errors()[0].Summary(), "invalid project ID")
}

func TestProjectDelete_rejectsProjectIDOutsideUint32(t *testing.T) {
	ctx := context.Background()
	reqState := projectResourceTestState(t, projectModel{
		ID:    types.StringValue("4294967296"),
		OrgID: types.StringValue("42"),
		Name:  types.StringValue("api"),
	})
	req := resource.DeleteRequest{State: reqState}
	resp := resource.DeleteResponse{State: reqState}

	(&ProjectResource{}).Delete(ctx, req, &resp)

	require.True(t, resp.Diagnostics.HasError())
	require.Contains(t, resp.Diagnostics.Errors()[0].Summary(), "invalid project ID")
}
