package project

import (
	"net/http"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/stretchr/testify/require"

	"github.com/uptrace/terraform/testutil/plancheck"
)

func tokenPlan(name string) *projectTokenModel {
	return &projectTokenModel{
		ID: types.StringNull(), ProjectID: types.StringValue("21"), Name: types.StringValue(name),
		Token: types.StringNull(), DSN: types.StringNull(),
	}
}

func storedToken() *projectTokenModel {
	m := tokenPlan("token")
	m.ID = types.StringValue("9")
	m.Token = types.StringValue("secret")
	m.DSN = types.StringValue("https://secret@uptrace.test/21")
	return m
}

// TestProjectTokenModifyPlan_validatesOnTheServer pins how a plan asks the
// server about a token it creates or renames.
func TestProjectTokenModifyPlan_validatesOnTheServer(t *testing.T) {
	const (
		createPath = "POST /internal/v1/projects/21/tokens/validate"
		updatePath = "POST /internal/v1/projects/21/tokens/9/validate"
	)
	run := func(t *testing.T, srv *plancheck.Server, state, plan *projectTokenModel) []string {
		r := &ProjectTokenResource{client: plancheck.Client(t, srv, true)}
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
		require.Equal(t, []string{createPath}, run(t, okServer(), nil, tokenPlan("token")))
	})

	t.Run("a rename asks the update's route", func(t *testing.T) {
		renamed := storedToken()
		renamed.Name = types.StringValue("renamed")
		require.Equal(t, []string{updatePath}, run(t, okServer(), storedToken(), renamed))
	})

	// A changed project_id replaces the token (RequiresReplace): the old token
	// is not the new project's, and an update would be answered 404 and skipped.
	t.Run("a move to another project asks that project's create route", func(t *testing.T) {
		moved := tokenPlan("token")
		moved.ProjectID = types.StringValue("22")
		require.Equal(t, []string{"POST /internal/v1/projects/22/tokens/validate"},
			run(t, okServer(), storedToken(), moved))
	})

	t.Run("an unchanged token asks nothing", func(t *testing.T) {
		require.Empty(t, run(t, okServer(), storedToken(), storedToken()))
	})

	t.Run("a limit reached fails the plan", func(t *testing.T) {
		srv := &plancheck.Server{Answers: []int{http.StatusConflict}}
		r := &ProjectTokenResource{client: plancheck.Client(t, srv, true)}
		diags := plancheck.ModifyPlan(t, r, nil, tokenPlan("token"))
		require.True(t, diags.HasError())
		require.Contains(t, diags.Errors()[0].Summary(), "refuses this project token")
	})
}
