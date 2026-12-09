package org

import (
	"net/http"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/stretchr/testify/require"

	"github.com/uptrace/terraform/testutil/plancheck"
)

func memberPlan(role string) *orgMemberModel {
	return &orgMemberModel{
		ID: types.StringNull(), OrgID: types.StringValue("3"), Email: types.StringValue("a@example.test"),
		Role: types.StringValue(role), TeamIDs: types.SetValueMust(types.StringType, nil),
		ProjectOverrides: types.MapNull(types.StringType),
		Status:           types.StringNull(), OrgUserID: types.StringNull(),
	}
}

func storedMember() *orgMemberModel {
	m := memberPlan("member")
	m.ID = types.StringValue("3:a@example.test")
	m.Status = types.StringValue("active")
	m.OrgUserID = types.StringValue("11")
	return m
}

// TestOrgMemberModifyPlan_validatesOnTheServer pins how a plan asks the
// server about a membership it sets.
func TestOrgMemberModifyPlan_validatesOnTheServer(t *testing.T) {
	const setPath = "POST /internal/v1/orgs/3/members/by-email/validate"
	run := func(t *testing.T, srv *plancheck.Server, state, plan *orgMemberModel) ([]string, bool) {
		r := &OrgMemberResource{client: plancheck.Client(t, srv, true)}
		var st any
		if state != nil {
			st = state
		}
		diags := plancheck.ModifyPlan(t, r, st, plan)
		return srv.Paths(), diags.HasError()
	}
	okServer := func() *plancheck.Server {
		return &plancheck.Server{Answers: []int{http.StatusOK}, OK: `{"ok": true}`}
	}

	t.Run("a new membership asks the set's route", func(t *testing.T) {
		paths, failed := run(t, okServer(), nil, memberPlan("member"))
		require.False(t, failed)
		require.Equal(t, []string{setPath}, paths)
	})

	t.Run("a role change asks the set's route", func(t *testing.T) {
		promoted := storedMember()
		promoted.Role = types.StringValue("admin")
		paths, failed := run(t, okServer(), storedMember(), promoted)
		require.False(t, failed)
		require.Equal(t, []string{setPath}, paths)
	})

	t.Run("an unchanged membership asks nothing", func(t *testing.T) {
		paths, _ := run(t, okServer(), storedMember(), storedMember())
		require.Empty(t, paths)
	})

	t.Run("a refusal fails the plan", func(t *testing.T) {
		_, failed := run(t, &plancheck.Server{Answers: []int{http.StatusBadRequest}}, nil, memberPlan("member"))
		require.True(t, failed)
	})

	t.Run("an org_id the provider cannot send fails the plan and asks nothing", func(t *testing.T) {
		plan := memberPlan("member")
		plan.OrgID = types.StringValue("abc")
		paths, failed := run(t, okServer(), nil, plan)
		require.True(t, failed)
		require.Empty(t, paths)
	})
}

func storedOrgUser(role string) *orgUserModel {
	return &orgUserModel{
		ID: types.StringValue("11"), OrgID: types.StringValue("3"),
		UserID: types.StringValue("7"), Role: types.StringValue(role),
	}
}

// TestOrgUserModifyPlan_validatesTheRole pins how a plan asks the server about
// a role change of a membership in the state.
func TestOrgUserModifyPlan_validatesTheRole(t *testing.T) {
	run := func(t *testing.T, srv *plancheck.Server, state, plan *orgUserModel) ([]string, bool) {
		r := &OrgUserResource{client: plancheck.Client(t, srv, true)}
		diags := plancheck.ModifyPlan(t, r, state, plan)
		return srv.Paths(), diags.HasError()
	}

	t.Run("a role change asks the role's route", func(t *testing.T) {
		srv := &plancheck.Server{Answers: []int{http.StatusOK}, OK: `{"ok": true}`}
		paths, failed := run(t, srv, storedOrgUser("member"), storedOrgUser("admin"))
		require.False(t, failed)
		require.Equal(t, []string{"POST /internal/v1/orgs/3/users/11/validate"}, paths)
	})

	t.Run("an unchanged role asks nothing", func(t *testing.T) {
		srv := &plancheck.Server{Answers: []int{http.StatusBadRequest}}
		paths, failed := run(t, srv, storedOrgUser("member"), storedOrgUser("member"))
		require.False(t, failed)
		require.Empty(t, paths)
	})

	t.Run("demoting the last owner fails the plan", func(t *testing.T) {
		srv := &plancheck.Server{Answers: []int{http.StatusConflict}}
		_, failed := run(t, srv, storedOrgUser("owner"), storedOrgUser("member"))
		require.True(t, failed)
	})

	t.Run("an org_id the provider cannot send fails the plan and asks nothing", func(t *testing.T) {
		state, plan := storedOrgUser("member"), storedOrgUser("admin")
		state.OrgID, plan.OrgID = types.StringValue("abc"), types.StringValue("abc")
		srv := &plancheck.Server{Answers: []int{http.StatusOK}, OK: `{"ok": true}`}
		paths, failed := run(t, srv, state, plan)
		require.True(t, failed)
		require.Empty(t, paths)
	})
}
