package tfutil

import (
	"context"
	"net/http"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/stretchr/testify/require"

	"github.com/uptrace/terraform/api"
	"github.com/uptrace/terraform/client"
	"github.com/uptrace/terraform/testutil/plancheck"
)

// TestCheckOnServer pins which answers of a validate route fail the plan:
// those that refuse the write whoever asks. An answer about the caller, or a
// server without the route, does not.
func TestCheckOnServer(t *testing.T) {
	check := func(t *testing.T, srv *plancheck.Server) diag.Diagnostics {
		c := plancheck.Client(t, srv, true)
		var diags diag.Diagnostics
		checkOnServer(context.Background(), &diags, "org", func(ctx context.Context) error {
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

// checkedModel is the model of checkedResource: a child of a parent that
// RequiresReplace names.
type checkedModel struct {
	ID       types.String `tfsdk:"id"`
	ParentID types.String `tfsdk:"parent_id"`
	Name     types.String `tfsdk:"name"`
}

// checkedResource is a resource whose ModifyPlan runs CheckPlanOnServer with
// check.
type checkedResource struct {
	client *client.Client
	check  ServerCheck[checkedModel]
}

func (r *checkedResource) Metadata(context.Context, resource.MetadataRequest, *resource.MetadataResponse) {
}

func (r *checkedResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{Attributes: map[string]schema.Attribute{
		"id":        schema.StringAttribute{Computed: true},
		"parent_id": schema.StringAttribute{Required: true},
		"name":      schema.StringAttribute{Required: true},
	}}
}

func (r *checkedResource) Create(context.Context, resource.CreateRequest, *resource.CreateResponse) {}
func (r *checkedResource) Read(context.Context, resource.ReadRequest, *resource.ReadResponse)       {}
func (r *checkedResource) Update(context.Context, resource.UpdateRequest, *resource.UpdateResponse) {}
func (r *checkedResource) Delete(context.Context, resource.DeleteRequest, *resource.DeleteResponse) {}

func (r *checkedResource) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	CheckPlanOnServer(ctx, r.client, req, resp, r.check)
}

// TestCheckPlanOnServer pins when a plan asks the server, which route it asks,
// and what stops it.
func TestCheckPlanOnServer(t *testing.T) {
	const (
		createPath = "POST /internal/v1/orgs/validate"
		updatePath = "POST /internal/v1/orgs/5/validate"
		budgetPath = "POST /internal/v1/orgs/5/budget/validate"
	)
	stored := func() *checkedModel {
		return &checkedModel{
			ID:       types.StringValue("5"),
			ParentID: types.StringValue("3"),
			Name:     types.StringValue("child"),
		}
	}
	renamed := func() *checkedModel {
		m := stored()
		m.Name = types.StringValue("renamed")
		return m
	}
	// check asks the create's route for a create, and the update's then the
	// budget's for an update, each of the org the state names.
	check := func(c *client.Client) ServerCheck[checkedModel] {
		return ServerCheck[checkedModel]{
			ForcesNew: []path.Path{path.Root("parent_id")},
			Create: func(_ context.Context, plan *checkedModel) ([]ServerCall, diag.Diagnostics) {
				return []ServerCall{{What: "child", Send: func(ctx context.Context) error {
					_, err := c.API.ValidateOrgCreate(ctx, api.OrgCreateRequest{Name: plan.Name.ValueString()})
					return err
				}}}, nil
			},
			Update: func(_ context.Context, plan, state *checkedModel) ([]ServerCall, diag.Diagnostics) {
				var diags diag.Diagnostics
				if state.ID.ValueString() != "5" {
					diags.AddError("invalid id", state.ID.ValueString())
					return nil, diags
				}
				return []ServerCall{
					{What: "child", Send: func(ctx context.Context) error {
						_, err := c.API.ValidateOrgUpdate(ctx, api.ValidateOrgUpdateRequest{OrgID: 5},
							api.OrgUpdateRequest{Name: plan.Name.ValueString()})
						return err
					}},
					{What: "child budget", Send: func(ctx context.Context) error {
						_, err := c.API.ValidateOrgBudgetUpdate(ctx, api.ValidateOrgBudgetUpdateRequest{OrgID: 5},
							api.OrgUpdateBudgetRequest{Budget: 1})
						return err
					}},
				}, diags
			},
		}
	}
	okServer := func() *plancheck.Server {
		return &plancheck.Server{Answers: []int{http.StatusOK}, OK: `{"ok": true}`}
	}
	run := func(t *testing.T, srv *plancheck.Server, validateOnPlan bool, state, plan *checkedModel,
		edit func(*ServerCheck[checkedModel]),
	) ([]string, diag.Diagnostics) {
		c := plancheck.Client(t, srv, validateOnPlan)
		r := &checkedResource{client: c, check: check(c)}
		if edit != nil {
			edit(&r.check)
		}
		var st any
		if state != nil {
			st = state
		}
		diags := plancheck.ModifyPlan(t, r, st, plan)
		return srv.Paths(), diags
	}

	t.Run("a create asks the create's calls", func(t *testing.T) {
		paths, diags := run(t, okServer(), true, nil, stored(), nil)
		require.Empty(t, diags, "%v", diags)
		require.Equal(t, []string{createPath}, paths)
	})

	t.Run("a changed parent asks the create's calls", func(t *testing.T) {
		moved := stored()
		moved.ParentID = types.StringValue("4")
		paths, diags := run(t, okServer(), true, stored(), moved, nil)
		require.Empty(t, diags, "%v", diags)
		require.Equal(t, []string{createPath}, paths)
	})

	t.Run("a change asks the update's calls in order", func(t *testing.T) {
		paths, diags := run(t, okServer(), true, stored(), renamed(), nil)
		require.Empty(t, diags, "%v", diags)
		require.Equal(t, []string{updatePath, budgetPath}, paths)
	})

	t.Run("an unchanged resource asks nothing", func(t *testing.T) {
		paths, diags := run(t, okServer(), true, stored(), stored(), nil)
		require.Empty(t, diags, "%v", diags)
		require.Empty(t, paths)
	})

	// A value another resource computes is checked when Terraform plans the
	// resource again at the apply.
	t.Run("an unknown configured value asks nothing", func(t *testing.T) {
		plan := renamed()
		plan.Name = types.StringUnknown()
		paths, diags := run(t, okServer(), true, stored(), plan, nil)
		require.Empty(t, diags, "%v", diags)
		require.Empty(t, paths)
	})

	t.Run("validate_on_plan = false asks nothing", func(t *testing.T) {
		paths, diags := run(t, okServer(), false, nil, stored(), nil)
		require.Empty(t, diags, "%v", diags)
		require.Empty(t, paths)
	})

	t.Run("the first refusal stops the calls after it", func(t *testing.T) {
		paths, diags := run(t, &plancheck.Server{Answers: []int{http.StatusBadRequest}}, true, stored(), renamed(), nil)
		require.True(t, diags.HasError())
		require.Contains(t, diags.Errors()[0].Summary(), "refuses this child")
		require.Equal(t, []string{updatePath}, paths)
	})

	// A configuration the provider cannot send fails the plan, as it would fail
	// the apply.
	t.Run("a builder's error fails the plan and asks nothing", func(t *testing.T) {
		state := stored()
		state.ID = types.StringValue("abc")
		plan := renamed()
		plan.ID = state.ID
		paths, diags := run(t, okServer(), true, state, plan, nil)
		require.True(t, diags.HasError())
		require.Equal(t, "invalid id", diags.Errors()[0].Summary())
		require.Empty(t, paths)
	})

	t.Run("a nil builder asks nothing", func(t *testing.T) {
		paths, diags := run(t, okServer(), true, nil, stored(), func(c *ServerCheck[checkedModel]) { c.Create = nil })
		require.Empty(t, diags, "%v", diags)
		require.Empty(t, paths)

		paths, diags = run(t, okServer(), true, stored(), renamed(), func(c *ServerCheck[checkedModel]) { c.Update = nil })
		require.Empty(t, diags, "%v", diags)
		require.Empty(t, paths)
	})
}
