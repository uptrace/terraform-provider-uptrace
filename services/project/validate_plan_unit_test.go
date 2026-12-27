package project

import (
	"net/http"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/stretchr/testify/require"

	"github.com/uptrace/terraform/testutil/plancheck"
)

func projectPlan(name string) *projectModel {
	return &projectModel{
		ID: types.StringNull(), OrgID: types.StringValue("3"), Name: types.StringValue(name),
		GroupByEnv: types.BoolNull(), GroupFuncsByService: types.BoolNull(), SemconvVersion: types.StringNull(),
		SkipMonitorStatusEmails: types.BoolNull(), SkipMonitorDisabledEmails: types.BoolNull(),
		SkipMonitorFailingEmails: types.BoolNull(), SkipMessageAttrs: types.BoolNull(),
		HAReplicaLabels: types.ListNull(types.StringType),
		SpanTimeRange:   types.StringNull(), LogTimeRange: types.StringNull(), EventTimeRange: types.StringNull(),
		SpanRetention: types.StringValue("1s"), LogRetention: types.StringNull(), EventRetention: types.StringNull(),
		MetricRetention: types.StringNull(), ProfileRetention: types.StringNull(),
	}
}

func storedProject() *projectModel {
	m := projectPlan("project")
	m.ID = types.StringValue("21")
	return m
}

// TestModifyPlan_validatesOnTheServer pins how a plan asks the server about a
// project it creates or changes.
func TestModifyPlan_validatesOnTheServer(t *testing.T) {
	const (
		createPath      = "POST /internal/v1/orgs/3/projects/validate"
		updatePath      = "POST /internal/v1/projects/21/validate"
		createPatchPath = "POST /internal/v1/orgs/3/projects/validate/patch"
		updatePatchPath = "POST /internal/v1/projects/21/validate/patch"
	)
	withTimeRange := func(m *projectModel) *projectModel {
		m.SpanTimeRange = types.StringValue("6h")
		return m
	}
	ok := func(t *testing.T, state, plan *projectModel) []string {
		srv := &plancheck.Server{Answers: []int{http.StatusOK}, OK: `{"ok": true}`}
		r := &ProjectResource{client: plancheck.Client(t, srv, true)}
		var st any
		if state != nil {
			st = state
		}
		diags := plancheck.ModifyPlan(t, r, st, plan)
		require.Empty(t, diags, "%v", diags)
		return srv.Paths()
	}

	t.Run("a create asks the create's route", func(t *testing.T) {
		require.Equal(t, []string{createPath}, ok(t, nil, projectPlan("project")))
	})

	t.Run("a change asks the update's route", func(t *testing.T) {
		renamed := storedProject()
		renamed.Name = types.StringValue("renamed")
		require.Equal(t, []string{updatePath}, ok(t, storedProject(), renamed))
	})

	// A changed org_id replaces the project (RequiresReplace), which the new
	// org's create rules decide, not the old project's update.
	t.Run("a move to another org asks that org's create routes", func(t *testing.T) {
		moved := withTimeRange(projectPlan("project"))
		moved.OrgID = types.StringValue("4")
		require.Equal(t, []string{
			"POST /internal/v1/orgs/4/projects/validate",
			"POST /internal/v1/orgs/4/projects/validate/patch",
		}, ok(t, storedProject(), moved))
	})

	t.Run("a create with time ranges asks the patch's route of the org too", func(t *testing.T) {
		require.Equal(t, []string{createPath, createPatchPath},
			ok(t, nil, withTimeRange(projectPlan("project"))))
	})

	t.Run("a change with time ranges asks the patch's route too", func(t *testing.T) {
		require.Equal(t, []string{updatePath, updatePatchPath},
			ok(t, storedProject(), withTimeRange(storedProject())))
	})

	t.Run("a refused patch fails the plan", func(t *testing.T) {
		srv := &plancheck.Server{Answers: []int{http.StatusOK, http.StatusBadRequest}, OK: `{"ok": true}`}
		r := &ProjectResource{client: plancheck.Client(t, srv, true)}
		diags := plancheck.ModifyPlan(t, r, storedProject(), withTimeRange(storedProject()))
		require.True(t, diags.HasError())
		require.Contains(t, diags.Errors()[0].Detail(), plancheck.Refusal)
		require.Equal(t, []string{updatePath, updatePatchPath}, srv.Paths())
	})

	t.Run("a refused project asks nothing of the patch", func(t *testing.T) {
		srv := &plancheck.Server{Answers: []int{http.StatusBadRequest}}
		r := &ProjectResource{client: plancheck.Client(t, srv, true)}
		diags := plancheck.ModifyPlan(t, r, nil, withTimeRange(projectPlan("project")))
		require.True(t, diags.HasError())
		require.Equal(t, []string{createPath}, srv.Paths())
	})

	t.Run("an unchanged project asks nothing", func(t *testing.T) {
		require.Empty(t, ok(t, storedProject(), storedProject()))
	})

	t.Run("a refusal fails the plan with the server's message", func(t *testing.T) {
		srv := &plancheck.Server{Answers: []int{http.StatusBadRequest}}
		r := &ProjectResource{client: plancheck.Client(t, srv, true)}
		diags := plancheck.ModifyPlan(t, r, nil, projectPlan("project"))
		require.True(t, diags.HasError())
		require.Contains(t, diags.Errors()[0].Summary(), "refuses this project")
		require.Contains(t, diags.Errors()[0].Detail(), plancheck.Refusal)
	})

	t.Run("a field the provider cannot send fails the plan and asks nothing", func(t *testing.T) {
		srv := &plancheck.Server{Answers: []int{http.StatusOK}, OK: `{"ok": true}`}
		r := &ProjectResource{client: plancheck.Client(t, srv, true)}
		plan := projectPlan("project")
		plan.SpanRetention = types.StringValue("forever")
		diags := plancheck.ModifyPlan(t, r, nil, plan)
		require.True(t, diags.HasError())
		require.Empty(t, srv.Paths())
	})
}
