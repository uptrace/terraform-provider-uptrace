package monitor

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/stretchr/testify/require"

	"github.com/uptrace/terraform/testutil/plancheck"
)

// thresholdAnswer is a threshold monitor as the validate route answers it.
func thresholdAnswer() string {
	b, err := json.Marshal(map[string]any{"monitor": map[string]any{
		"id": 0, "type": "threshold", "name": "Dev: threshold", "description": "",
		"status": "active", "channelIds": []any{}, "trendAggFunc": "sum", "trendSensitivity": "medium",
		"repeatInterval": map[string]any{"strategy": "fixed", "interval": 3_600_000},
		"params":         json.RawMessage(serverParams["threshold"]),
	}})
	if err != nil {
		panic(err)
	}
	return string(b)
}

// validateServer answers the plan's requests with answers; a 200 carries a
// threshold monitor.
func validateServer(answers ...int) *plancheck.Server {
	return &plancheck.Server{Answers: answers, OK: thresholdAnswer()}
}

// planWith runs ModifyPlan for a threshold monitor whose configuration is
// config, over state (nil for a create), against srv.
func planWith(
	t *testing.T, srv *plancheck.Server, validateOnPlan bool, state, config *monitorModel,
) diag.Diagnostics {
	t.Helper()
	r := &monitorResource{kind: kindByName(t, "threshold"), client: plancheck.Client(t, srv, validateOnPlan)}
	planned := config
	if state != nil {
		// The plan carries what the state computed, as UseStateForUnknown plans it.
		withState := *config
		withState.ID, withState.Status = state.ID, state.Status
		planned = &withState
	}
	return plancheck.ModifyPlan(t, r, ptrOrNil(state), planned)
}

// ptrOrNil keeps a nil state an untyped nil, which plancheck reads as a create.
func ptrOrNil(state *monitorModel) any {
	if state == nil {
		return nil
	}
	return state
}

// thresholdConfig is a threshold monitor's configuration, and storedThreshold
// the state the same monitor holds once saved as monitor 7.
func thresholdConfig(t *testing.T) *monitorModel {
	k := kindByName(t, "threshold")
	return testModel(t, k, paramsFromServer(t, k))
}

func storedThreshold(t *testing.T) *monitorModel {
	state := thresholdConfig(t)
	state.ID = types.StringValue("7")
	state.Status = types.StringValue("active")
	return state
}

// TestModifyPlan_validatesOnTheServer pins how a plan asks the server about a
// monitor it creates or changes (validateOnServer).
func TestModifyPlan_validatesOnTheServer(t *testing.T) {
	const (
		createPath = "POST /internal/v1/monitors/21/validate/threshold"
		updatePath = "POST /internal/v1/monitors/21/7/validate/threshold"
	)

	t.Run("a create asks the create's route", func(t *testing.T) {
		srv := validateServer(http.StatusOK)
		diags := planWith(t, srv, true, nil, thresholdConfig(t))
		require.Empty(t, diags, "%v", diags)
		require.Equal(t, []string{createPath}, srv.Paths())
	})

	// A changed project_id replaces the monitor (RequiresReplace): the old
	// monitor is not the new project's, and an update would be answered 404
	// and skipped.
	t.Run("a move to another project asks that project's create route", func(t *testing.T) {
		srv := validateServer(http.StatusOK)
		moved := thresholdConfig(t)
		moved.ProjectID = types.StringValue("22")
		diags := planWith(t, srv, true, storedThreshold(t), moved)
		require.Empty(t, diags, "%v", diags)
		require.Equal(t, []string{"POST /internal/v1/monitors/22/validate/threshold"}, srv.Paths())
	})

	t.Run("a refusal fails the plan with the server's message", func(t *testing.T) {
		srv := validateServer(http.StatusBadRequest)
		diags := planWith(t, srv, true, storedThreshold(t), renamed(t))
		require.True(t, diags.HasError())
		require.Contains(t, diags.Errors()[0].Summary(), "refuses this threshold monitor")
		require.Contains(t, diags.Errors()[0].Detail(), plancheck.Refusal)
		require.Equal(t, []string{updatePath}, srv.Paths())
	})

	t.Run("an unchanged monitor asks nothing", func(t *testing.T) {
		srv := validateServer(http.StatusBadRequest)
		diags := planWith(t, srv, true, storedThreshold(t), thresholdConfig(t))
		require.False(t, diags.HasError(), "%v", diags)
		require.Empty(t, srv.Paths())
	})

	// A server that predates the routes answers 404 on both paths.
	t.Run("a server without the route is not held to it", func(t *testing.T) {
		srv := validateServer(http.StatusNotFound)
		diags := planWith(t, srv, true, storedThreshold(t), renamed(t))
		require.Empty(t, diags, "%v", diags)
		require.Len(t, srv.Paths(), 1)
	})

	t.Run("a value still unknown asks nothing", func(t *testing.T) {
		srv := validateServer(http.StatusBadRequest)
		config := thresholdConfig(t)
		config.ChannelIDs = types.SetUnknown(types.StringType)
		diags := planWith(t, srv, true, nil, config)
		require.False(t, diags.HasError(), "%v", diags)
		require.Empty(t, srv.Paths())
	})

	t.Run("validate_on_plan = false asks nothing", func(t *testing.T) {
		srv := validateServer(http.StatusBadRequest)
		diags := planWith(t, srv, false, nil, thresholdConfig(t))
		require.False(t, diags.HasError(), "%v", diags)
		require.Empty(t, srv.Paths())
	})

	t.Run("a bad gateway is asked again", func(t *testing.T) {
		srv := validateServer(http.StatusBadGateway, http.StatusOK)
		diags := planWith(t, srv, true, nil, thresholdConfig(t))
		require.Empty(t, diags, "%v", diags)
		require.Equal(t, []string{createPath, createPath}, srv.Paths())
	})

	t.Run("another failure only warns", func(t *testing.T) {
		srv := validateServer(http.StatusForbidden)
		diags := planWith(t, srv, true, nil, thresholdConfig(t))
		require.False(t, diags.HasError(), "%v", diags)
		require.Len(t, diags.Warnings(), 1)
		require.True(t, strings.HasPrefix(diags.Warnings()[0].Summary(), "could not validate"))
	})
}

// renamed is the stored threshold monitor's configuration with a new name: a
// real change, which the plan asks the server about.
func renamed(t *testing.T) *monitorModel {
	config := thresholdConfig(t)
	config.Name = types.StringValue("renamed")
	return config
}
