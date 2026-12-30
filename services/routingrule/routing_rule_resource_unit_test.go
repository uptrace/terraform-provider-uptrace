package routingrule

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
	"github.com/stretchr/testify/require"

	"github.com/uptrace/terraform/api"
	"github.com/uptrace/terraform/testutil/plancheck"
	"github.com/uptrace/terraform/testutil/tfconfig"
)

// highToPager is a routing rule that delivers the high alerts of monitor 3 to
// channel 5, as a configuration states it.
func highToPager() *routingRuleModel {
	return &routingRuleModel{
		ID:          types.StringNull(),
		ProjectID:   types.StringValue("21"),
		Name:        types.StringValue("high to pager"),
		Subject:     types.StringValue("alert"),
		AllMonitors: types.BoolValue(false),
		MonitorIDs:  types.SetValueMust(types.StringType, []attr.Value{types.StringValue("3")}),
		Matchers: types.ListValueMust(types.ObjectType{AttrTypes: matcherAttrTypes}, []attr.Value{
			types.ObjectValueMust(matcherAttrTypes, map[string]attr.Value{
				"key": types.StringValue("alert.priority"),
				"op":  types.StringValue("="),
				"value": types.ListValueMust(types.StringType, []attr.Value{
					types.StringValue("high"),
				}),
			}),
			types.ObjectValueMust(matcherAttrTypes, map[string]attr.Value{
				"key":   types.StringValue("alert.monitor_tag"),
				"op":    types.StringValue("exists"),
				"value": types.ListValueMust(types.StringType, []attr.Value{}),
			}),
		}),
		ChannelIDs: types.SetValueMust(types.StringType, []attr.Value{types.StringValue("5")}),
		Expression: types.StringNull(),
	}
}

// highToPagerAnswer is highToPager as the server answers it, saved as rule 7.
const highToPagerAnswer = `{"routingRule": {"id": 7, "projectId": 21, "name": "high to pager", "subject": "alert",
	"allMonitors": false, "monitorIds": [3],
	"matchers": [{"key": "alert.priority", "op": "=", "value": ["high"]},
		{"key": "alert.monitor_tag", "op": "exists", "value": []}],
	"channelIds": [5], "createdAt": 1, "updatedAt": 1}}`

func storedHighToPager() *routingRuleModel {
	m := highToPager()
	m.ID = types.StringValue("7")
	return m
}

func TestRequest_statesEveryField(t *testing.T) {
	body, diags := highToPager().request(context.Background())
	require.False(t, diags.HasError(), "request: %v", diags)

	got, err := json.Marshal(body)
	require.NoError(t, err)
	require.JSONEq(t, `{"name": "high to pager", "allMonitors": false, "monitorIds": [3],
		"matchers": [{"key": "alert.priority", "op": "=", "value": ["high"]},
			{"key": "alert.monitor_tag", "op": "exists", "value": []}],
		"channelIds": [5], "expression": ""}`, string(got),
		"a save replaces the whole rule, so an omitted expression is sent empty")
}

func TestRequest_refusesANonDecimalChannelID(t *testing.T) {
	m := highToPager()
	m.ChannelIDs = types.SetValueMust(types.StringType, []attr.Value{types.StringValue("pager")})
	_, diags := m.request(context.Background())
	require.True(t, diags.HasError())
	require.Equal(t, "invalid ID", diags.Errors()[0].Summary())
}

// The answer to a save reads back as the configuration that made it, so the
// apply is consistent and the next plan shows no change.
func TestApply_readsBackTheConfiguration(t *testing.T) {
	var answer api.RoutingRuleResponse
	require.NoError(t, json.Unmarshal([]byte(highToPagerAnswer), &answer))

	got := highToPager()
	diags := got.apply(context.Background(), &answer.RoutingRule)
	require.False(t, diags.HasError(), "apply: %v", diags)
	require.Equal(t, storedHighToPager(), got)
}

// An app version from before the subject answers no subject and refuses the key.
func TestApply_noSubject(t *testing.T) {
	m := highToPager()
	diags := m.apply(context.Background(), &api.RoutingRule{
		ID: 7, Name: "high to pager", AllMonitors: true, ChannelIDs: []uint64{5},
	})
	require.False(t, diags.HasError(), "apply: %v", diags)
	require.Equal(t, types.StringValue("alert"), m.Subject)

	body, diags := m.request(context.Background())
	require.False(t, diags.HasError(), "request: %v", diags)
	require.Nil(t, body.Subject)
}

func TestApply_subject(t *testing.T) {
	m := highToPager()
	diags := m.apply(context.Background(), &api.RoutingRule{
		ID: 7, Name: "incidents", Subject: api.RoutingRuleSubjectIncident, AllMonitors: true, ChannelIDs: []uint64{5},
	})
	require.False(t, diags.HasError(), "apply: %v", diags)
	require.Equal(t, types.StringValue("incident"), m.Subject)

	body, diags := m.request(context.Background())
	require.False(t, diags.HasError(), "request: %v", diags)
	require.Equal(t, api.RoutingRuleSubjectIncident, *body.Subject)
}

func TestApply_expressionAndEmptyLists(t *testing.T) {
	m := highToPager()
	diags := m.apply(context.Background(), &api.RoutingRule{
		ID: 7, Name: "everything", AllMonitors: true,
		Matchers:   []api.AlertMatcher{{Key: "alert.monitor_tag", Op: "exists"}},
		ChannelIDs: []uint64{5},
		Expression: `"team:backend" in monitorTags()`,
	})
	require.False(t, diags.HasError(), "apply: %v", diags)
	require.Equal(t, types.StringValue(`"team:backend" in monitorTags()`), m.Expression)
	require.Equal(t, types.SetValueMust(types.StringType, []attr.Value{}), m.MonitorIDs,
		"no monitor reads as the empty set the default plans")
	var matchers []matcherModel
	require.False(t, m.Matchers.ElementsAs(context.Background(), &matchers, false).HasError())
	require.Equal(t, types.ListValueMust(types.StringType, []attr.Value{}), matchers[0].Value,
		"no value reads as the empty list the default plans")

	diags = m.apply(context.Background(), &api.RoutingRule{ID: 7, Name: "everything", AllMonitors: true})
	require.False(t, diags.HasError(), "apply: %v", diags)
	require.True(t, m.Expression.IsNull(), "the server answers none as an empty expression")
}

func TestValidateConfig(t *testing.T) {
	ctx := context.Background()
	r := &RoutingRuleResource{}
	var schemaResp resource.SchemaResponse
	r.Schema(ctx, resource.SchemaRequest{}, &schemaResp)
	require.False(t, schemaResp.Diagnostics.HasError())

	texts := func(values ...string) tftypes.Value {
		elems := make([]tftypes.Value, len(values))
		for i, v := range values {
			elems[i] = tftypes.NewValue(tftypes.String, v)
		}
		return tftypes.NewValue(tftypes.List{ElementType: tftypes.String}, elems)
	}
	idSet := func(ids ...string) tftypes.Value {
		elems := make([]tftypes.Value, len(ids))
		for i, id := range ids {
			elems[i] = tftypes.NewValue(tftypes.String, id)
		}
		return tftypes.NewValue(tftypes.Set{ElementType: tftypes.String}, elems)
	}
	whenType := schemaResp.Schema.Attributes["matchers"].GetType().TerraformType(ctx)
	matcherType := whenType.(tftypes.List).ElementType
	matcher := func(op string, value tftypes.Value) tftypes.Value {
		return tftypes.NewValue(whenType, []tftypes.Value{
			tfconfig.ObjectOf(t, matcherType, map[string]tftypes.Value{
				"key":   tftypes.NewValue(tftypes.String, "service_name"),
				"op":    tftypes.NewValue(tftypes.String, op),
				"value": value,
			}),
		})
	}
	notifyAt := func(channelID string) path.Path {
		return path.Root("channel_ids").AtSetValue(types.StringValue(channelID))
	}
	nullList := tftypes.NewValue(tftypes.List{ElementType: tftypes.String}, nil)

	validateConfigTests := []struct {
		name  string
		set   map[string]tftypes.Value
		paths []path.Path
	}{
		{
			name: "a monitor in scope",
			set:  map[string]tftypes.Value{"monitor_ids": idSet("3")},
		},
		{
			name: "every monitor in scope",
			set:  map[string]tftypes.Value{"all_monitors": tftypes.NewValue(tftypes.Bool, true)},
		},
		{
			name:  "no scope",
			set:   map[string]tftypes.Value{},
			paths: []path.Path{path.Root("monitor_ids")},
		},
		{
			name: "every monitor and a list",
			set: map[string]tftypes.Value{
				"all_monitors": tftypes.NewValue(tftypes.Bool, true),
				"monitor_ids":  idSet("3"),
			},
			paths: []path.Path{path.Root("monitor_ids")},
		},
		// The state writes an ID back in decimal with no leading zero, so
		// another spelling would end the apply inconsistent (terraform:QS-1).
		{
			name:  "a monitor ID with a leading zero",
			set:   map[string]tftypes.Value{"monitor_ids": idSet("3", "012")},
			paths: []path.Path{path.Root("monitor_ids").AtSetValue(types.StringValue("012"))},
		},
		{
			name:  "a monitor ID that is not a number",
			set:   map[string]tftypes.Value{"monitor_ids": idSet("checkout")},
			paths: []path.Path{path.Root("monitor_ids").AtSetValue(types.StringValue("checkout"))},
		},
		{
			name: "a monitor ID still unknown",
			set: map[string]tftypes.Value{"monitor_ids": tftypes.NewValue(tftypes.Set{ElementType: tftypes.String},
				[]tftypes.Value{tftypes.NewValue(tftypes.String, tftypes.UnknownValue)})},
		},
		{
			name: "a channel",
			set:  map[string]tftypes.Value{"monitor_ids": idSet("3"), "channel_ids": idSet("5")},
		},
		{
			name:  "a channel ID with a leading zero",
			set:   map[string]tftypes.Value{"monitor_ids": idSet("3"), "channel_ids": idSet("5", "05")},
			paths: []path.Path{notifyAt("05")},
		},
		{
			name:  "a channel ID that is not a number",
			set:   map[string]tftypes.Value{"monitor_ids": idSet("3"), "channel_ids": idSet("pager")},
			paths: []path.Path{notifyAt("pager")},
		},
		{
			name: "a monitor still unknown",
			set: map[string]tftypes.Value{
				"monitor_ids": tftypes.NewValue(tftypes.Set{ElementType: tftypes.String}, tftypes.UnknownValue),
			},
		},
		{
			name: "= with values",
			set:  map[string]tftypes.Value{"all_monitors": tftypes.NewValue(tftypes.Bool, true), "matchers": matcher("=", texts("api", "web"))},
		},
		{
			name:  "= without a value",
			set:   map[string]tftypes.Value{"all_monitors": tftypes.NewValue(tftypes.Bool, true), "matchers": matcher("=", nullList)},
			paths: []path.Path{path.Root("matchers").AtListIndex(0).AtName("value")},
		},
		{
			name:  "~ with two patterns",
			set:   map[string]tftypes.Value{"all_monitors": tftypes.NewValue(tftypes.Bool, true), "matchers": matcher("~", texts("a.*", "b.*"))},
			paths: []path.Path{path.Root("matchers").AtListIndex(0).AtName("value")},
		},
		{
			name: "exists without a value",
			set:  map[string]tftypes.Value{"all_monitors": tftypes.NewValue(tftypes.Bool, true), "matchers": matcher("exists", nullList)},
		},
		{
			name:  "not exists with a value",
			set:   map[string]tftypes.Value{"all_monitors": tftypes.NewValue(tftypes.Bool, true), "matchers": matcher("not exists", texts("api"))},
			paths: []path.Path{path.Root("matchers").AtListIndex(0).AtName("value")},
		},
		{
			name:  "no scope and = without a value",
			set:   map[string]tftypes.Value{"matchers": matcher("=", nullList)},
			paths: []path.Path{path.Root("monitor_ids"), path.Root("matchers").AtListIndex(0).AtName("value")},
		},
	}
	for _, tt := range validateConfigTests {
		t.Run(tt.name, func(t *testing.T) {
			var resp resource.ValidateConfigResponse
			r.ValidateConfig(ctx, resource.ValidateConfigRequest{
				Config: tfconfig.ConfigOf(t, schemaResp.Schema, tt.set),
			}, &resp)
			var got []path.Path
			for _, d := range resp.Diagnostics.Errors() {
				if d, ok := d.(diag.DiagnosticWithPath); ok {
					got = append(got, d.Path())
				}
			}
			require.ElementsMatch(t, tt.paths, got, "ValidateConfig: %v", resp.Diagnostics)
		})
	}
}

// TestModifyPlan_validatesOnTheServer pins how a plan asks the server about a
// routing rule it creates or changes (tfutil.CheckPlanOnServer).
func TestModifyPlan_validatesOnTheServer(t *testing.T) {
	const (
		createPath = "POST /internal/v1/projects/21/routing-rules/validate"
		updatePath = "POST /internal/v1/projects/21/routing-rules/7/validate"
	)
	plan := func(t *testing.T, srv *plancheck.Server, state, planned *routingRuleModel) []string {
		r := &RoutingRuleResource{client: plancheck.Client(t, srv, true)}
		diags := plancheck.ModifyPlan(t, r, state, planned)
		require.Empty(t, diags, "%v", diags)
		return srv.Paths()
	}

	t.Run("a create asks the create's route", func(t *testing.T) {
		srv := &plancheck.Server{Answers: []int{http.StatusOK}, OK: highToPagerAnswer}
		require.Equal(t, []string{createPath}, plan(t, srv, nil, highToPager()))
	})

	t.Run("a change asks the update's route", func(t *testing.T) {
		srv := &plancheck.Server{Answers: []int{http.StatusOK}, OK: highToPagerAnswer}
		renamed := storedHighToPager()
		renamed.Name = types.StringValue("renamed")
		require.Equal(t, []string{updatePath}, plan(t, srv, storedHighToPager(), renamed))
	})

	// A changed project_id replaces the rule (RequiresReplace): the old rule
	// is not the new project's, and an update would be answered 404 and
	// skipped.
	t.Run("a move to another project asks that project's create route", func(t *testing.T) {
		srv := &plancheck.Server{Answers: []int{http.StatusOK}, OK: highToPagerAnswer}
		moved := storedHighToPager()
		moved.ProjectID = types.StringValue("22")
		require.Equal(t, []string{"POST /internal/v1/projects/22/routing-rules/validate"},
			plan(t, srv, storedHighToPager(), moved))
	})

	t.Run("an unchanged rule asks nothing", func(t *testing.T) {
		srv := &plancheck.Server{Answers: []int{http.StatusBadRequest}}
		require.Empty(t, plan(t, srv, storedHighToPager(), storedHighToPager()))
	})

	t.Run("a refusal fails the plan with the server's message", func(t *testing.T) {
		srv := &plancheck.Server{Answers: []int{http.StatusBadRequest}}
		r := &RoutingRuleResource{client: plancheck.Client(t, srv, true)}
		diags := plancheck.ModifyPlan(t, r, nil, highToPager())
		require.True(t, diags.HasError())
		require.Contains(t, diags.Errors()[0].Summary(), "refuses this routing rule")
		require.Contains(t, diags.Errors()[0].Detail(), plancheck.Refusal)
	})
}

func TestImportState(t *testing.T) {
	ctx := context.Background()
	var schemaResp resource.SchemaResponse
	(&RoutingRuleResource{}).Schema(ctx, resource.SchemaRequest{}, &schemaResp)
	require.False(t, schemaResp.Diagnostics.HasError())

	t.Run("project and rule", func(t *testing.T) {
		resp := resource.ImportStateResponse{State: tfsdk.State{
			Schema: schemaResp.Schema,
			Raw:    tftypes.NewValue(schemaResp.Schema.Type().TerraformType(ctx), nil),
		}}
		(&RoutingRuleResource{}).ImportState(ctx, resource.ImportStateRequest{ID: "21:7"}, &resp)
		require.False(t, resp.Diagnostics.HasError(), "%v", resp.Diagnostics)
		var projectID, id types.String
		require.False(t, resp.State.GetAttribute(ctx, path.Root("project_id"), &projectID).HasError())
		require.False(t, resp.State.GetAttribute(ctx, path.Root("id"), &id).HasError())
		require.Equal(t, "21", projectID.ValueString())
		require.Equal(t, "7", id.ValueString())
	})

	t.Run("a rule ID that is not a number", func(t *testing.T) {
		var resp resource.ImportStateResponse
		(&RoutingRuleResource{}).ImportState(ctx, resource.ImportStateRequest{ID: "21:pager"}, &resp)
		require.True(t, resp.Diagnostics.HasError())
		require.Contains(t, resp.Diagnostics.Errors()[0].Summary(), "invalid routing_rule_id in import ID")
	})
}
