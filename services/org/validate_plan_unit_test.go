package org

import (
	"net/http"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/stretchr/testify/require"

	"github.com/uptrace/terraform/testutil/plancheck"
)

func storedOrg() *orgModel {
	return &orgModel{ID: types.StringValue("3"), Name: types.StringValue("org"), Budget: types.Float64Value(100)}
}

// TestOrgModifyPlan_validatesOnTheServer pins how a plan asks the server about
// an org it creates or changes.
func TestOrgModifyPlan_validatesOnTheServer(t *testing.T) {
	run := func(t *testing.T, state, plan *orgModel) []string {
		srv := &plancheck.Server{Answers: []int{http.StatusOK}, OK: `{"ok": true}`}
		r := &OrgResource{client: plancheck.Client(t, srv, true)}
		var st any
		if state != nil {
			st = state
		}
		diags := plancheck.ModifyPlan(t, r, st, plan)
		require.Empty(t, diags, "%v", diags)
		return srv.Paths()
	}

	t.Run("a create asks the create's route", func(t *testing.T) {
		plan := &orgModel{ID: types.StringNull(), Name: types.StringValue("org"), Budget: types.Float64Null()}
		require.Equal(t, []string{"POST /internal/v1/orgs/validate"}, run(t, nil, plan))
	})

	t.Run("a rename asks the update's route", func(t *testing.T) {
		renamed := storedOrg()
		renamed.Name = types.StringValue("renamed")
		require.Equal(t, []string{"POST /internal/v1/orgs/3/validate"}, run(t, storedOrg(), renamed))
	})

	t.Run("a new budget asks the budget's route too", func(t *testing.T) {
		raised := storedOrg()
		raised.Budget = types.Float64Value(200)
		require.Equal(t, []string{
			"POST /internal/v1/orgs/3/validate",
			"POST /internal/v1/orgs/3/budget/validate",
		}, run(t, storedOrg(), raised))
	})

	t.Run("an unchanged org asks nothing", func(t *testing.T) {
		require.Empty(t, run(t, storedOrg(), storedOrg()))
	})
}
