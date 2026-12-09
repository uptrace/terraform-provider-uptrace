// Package plancheck drives a resource's ModifyPlan against a fake server, for
// the unit tests of the plan-time server check (tfutil.CheckPlanOnServer). It
// is its own package because testutil imports the provider, and with it every
// resource package, which a unit test inside one of them cannot import.
package plancheck

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strconv"
	"sync"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
	"github.com/stretchr/testify/require"

	"github.com/uptrace/terraform/client"
)

// Refusal is the body a 400 of Server carries: a validation problem whose
// detail a refused plan must show.
const Refusal = "the server refuses this for a test"

// Server records the requests a plan makes, and answers each with the next
// status of Answers; the last one repeats. A 200 carries OK, which must be a
// body the operation's response decodes.
type Server struct {
	Answers []int
	OK      string
	// Codes gives a status other than 200 a problem body with that code, such
	// as license_required for a 403. A 400 without one carries the code
	// validation.
	Codes map[int]string

	mu    sync.Mutex
	paths []string
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	s.paths = append(s.paths, r.Method+" "+r.URL.Path)
	status := s.Answers[min(len(s.paths), len(s.Answers))-1]
	s.mu.Unlock()

	switch status {
	case http.StatusOK:
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(s.OK))
	case http.StatusBadRequest:
		w.Header().Set("Content-Type", "application/problem+json")
		w.WriteHeader(status)
		code := "validation"
		if c, ok := s.Codes[status]; ok {
			code = c
		}
		_, _ = w.Write([]byte(`{"title": "Bad Request", "status": 400, "code": "` + code + `", "detail": "` + Refusal + `"}`))
	default:
		if code, ok := s.Codes[status]; ok {
			w.Header().Set("Content-Type", "application/problem+json")
			w.WriteHeader(status)
			_, _ = w.Write([]byte(`{"title": "refused", "status": ` + strconv.Itoa(status) +
				`, "code": "` + code + `", "detail": "` + Refusal + `"}`))
			return
		}
		w.WriteHeader(status)
	}
}

// Paths is each request the plan made, as "METHOD /path".
func (s *Server) Paths() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.paths...)
}

// Client is a provider client of srv, with validate_on_plan as given.
func Client(t *testing.T, srv *Server, validateOnPlan bool) *client.Client {
	t.Helper()
	ts := httptest.NewServer(srv)
	t.Cleanup(ts.Close)
	c, err := client.New(ts.URL, "token", "test")
	require.NoError(t, err)
	c.ValidateOnPlan = validateOnPlan
	return c
}

// ModifyPlan runs r's ModifyPlan for a plan of the model plan over the model
// state, nil for a create. The configuration is the plan: a test states
// unknown values in it for a value another resource computes.
func ModifyPlan(t *testing.T, r resource.ResourceWithModifyPlan, state, plan any) diag.Diagnostics {
	t.Helper()
	ctx := context.Background()

	var schemaResp resource.SchemaResponse
	r.Schema(ctx, resource.SchemaRequest{}, &schemaResp)
	require.False(t, schemaResp.Diagnostics.HasError(), "%v", schemaResp.Diagnostics)
	sch := schemaResp.Schema
	null := tftypes.NewValue(sch.Type().TerraformType(ctx), nil)

	req := resource.ModifyPlanRequest{
		Config: tfsdk.Config{Schema: sch, Raw: null},
		Plan:   tfsdk.Plan{Schema: sch, Raw: null},
		State:  tfsdk.State{Schema: sch, Raw: null},
	}
	require.False(t, req.Plan.Set(ctx, plan).HasError())
	// A config has no setter, so it takes the raw value of the plan.
	req.Config.Raw = req.Plan.Raw
	if state != nil {
		require.False(t, req.State.Set(ctx, state).HasError())
	}
	resp := resource.ModifyPlanResponse{Plan: req.Plan}
	r.ModifyPlan(ctx, req, &resp)
	return resp.Diagnostics
}
