package tfutil_test

import (
	"context"
	"net/http"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/stretchr/testify/require"

	"github.com/uptrace/terraform/api"
	"github.com/uptrace/terraform/testutil/plancheck"
	"github.com/uptrace/terraform/tfutil"
)

// TestCheckOnServer pins which answers of a validate route fail the plan:
// those that refuse the write whoever asks. An answer about the caller, or a
// server without the route, does not.
func TestCheckOnServer(t *testing.T) {
	check := func(t *testing.T, srv *plancheck.Server) diag.Diagnostics {
		c := plancheck.Client(t, srv, true)
		var diags diag.Diagnostics
		tfutil.CheckOnServer(context.Background(), &diags, "org", func(ctx context.Context) error {
			_, err := c.API.ValidateOrgCreate(ctx, api.OrgCreateRequest{Name: "org"})
			return err
		})
		return diags
	}

	for _, tc := range []struct {
		name  string
		srv   *plancheck.Server
		fails bool
		warns bool
	}{
		{"ok", &plancheck.Server{Answers: []int{http.StatusOK}, OK: `{"ok": true}`}, false, false},
		{"a refused body", &plancheck.Server{Answers: []int{http.StatusBadRequest}}, true, false},
		{"a limit reached", &plancheck.Server{Answers: []int{http.StatusConflict},
			Codes: map[int]string{http.StatusConflict: "conflict"}}, true, false},
		{"a license that refuses the write", &plancheck.Server{Answers: []int{http.StatusForbidden},
			Codes: map[int]string{http.StatusForbidden: "license_required"}}, true, false},
		{"a caller without the permission", &plancheck.Server{Answers: []int{http.StatusForbidden},
			Codes: map[int]string{http.StatusForbidden: "forbidden"}}, false, true},
		{"a server without the route", &plancheck.Server{Answers: []int{http.StatusNotFound}}, false, false},
		// An older server reads /orgs/validate as /orgs/:org_id, which has no
		// POST, so the org middleware refuses "validate" as an org id.
		{"a server that reads the route as an id", &plancheck.Server{Answers: []int{http.StatusBadRequest},
			Codes: map[int]string{http.StatusBadRequest: "route_param"}}, false, false},
		{"a server whose route takes no POST", &plancheck.Server{Answers: []int{http.StatusMethodNotAllowed}}, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			diags := check(t, tc.srv)
			require.Equal(t, tc.fails, diags.HasError(), "%v", diags)
			require.Equal(t, tc.warns, len(diags.Warnings()) > 0, "%v", diags)
			if tc.fails {
				require.Contains(t, diags.Errors()[0].Detail(), plancheck.Refusal)
			}
		})
	}
}
