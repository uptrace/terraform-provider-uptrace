package team

import (
	"net/http"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/stretchr/testify/require"

	"github.com/uptrace/terraform/testutil/plancheck"
)

func teamPlan(name string) *teamModel {
	return &teamModel{
		ID: types.StringNull(), OrgID: types.StringValue("3"),
		Name: types.StringValue(name), PermLevel: types.StringValue("view"),
	}
}

func storedTeam() *teamModel {
	m := teamPlan("team")
	m.ID = types.StringValue("5")
	return m
}

// TestModifyPlan_validatesOnTheServer pins how a plan asks the server about a
// team it creates, and that a change asks nothing.
func TestModifyPlan_validatesOnTheServer(t *testing.T) {
	const createPath = "POST /internal/v1/orgs/3/teams/validate"
	run := func(t *testing.T, srv *plancheck.Server, state, plan *teamModel) []string {
		r := &TeamResource{client: plancheck.Client(t, srv, true)}
		var st any
		if state != nil {
			st = state
		}
		diags := plancheck.ModifyPlan(t, r, st, plan)
		require.Empty(t, diags, "%v", diags)
		return srv.Paths()
	}
	okServer := func() *plancheck.Server {
		return &plancheck.Server{Answers: []int{http.StatusOK}, OK: `{"ok": true}`}
	}

	t.Run("a create asks the create's route", func(t *testing.T) {
		require.Equal(t, []string{createPath}, run(t, okServer(), nil, teamPlan("team")))
	})

	// The server's update refuses nothing but a body that does not decode, so it
	// has no validate route.
	t.Run("a change asks nothing", func(t *testing.T) {
		renamed := storedTeam()
		renamed.Name = types.StringValue("renamed")
		require.Empty(t, run(t, okServer(), storedTeam(), renamed))
	})

	// A changed org_id replaces the team (RequiresReplace): the old team is not
	// the new org's, and an update would be answered 404 and skipped.
	t.Run("a move to another org asks that org's create route", func(t *testing.T) {
		moved := teamPlan("team")
		moved.OrgID = types.StringValue("4")
		require.Equal(t, []string{"POST /internal/v1/orgs/4/teams/validate"},
			run(t, okServer(), storedTeam(), moved))
	})

	t.Run("an unchanged team asks nothing", func(t *testing.T) {
		require.Empty(t, run(t, okServer(), storedTeam(), storedTeam()))
	})

	// The org's team limit answers 409, which fails the plan as a 400 does.
	t.Run("a limit reached fails the plan", func(t *testing.T) {
		srv := &plancheck.Server{Answers: []int{http.StatusConflict}}
		r := &TeamResource{client: plancheck.Client(t, srv, true)}
		diags := plancheck.ModifyPlan(t, r, nil, teamPlan("team"))
		require.True(t, diags.HasError())
		require.Contains(t, diags.Errors()[0].Summary(), "refuses this team")
	})
}
