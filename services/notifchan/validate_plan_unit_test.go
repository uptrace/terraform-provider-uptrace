package notifchan

import (
	"net/http"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/stretchr/testify/require"

	"github.com/uptrace/terraform/api"
	"github.com/uptrace/terraform/client"
	"github.com/uptrace/terraform/testutil/plancheck"
)

// webhookAnswer is a channel as the validate route answers it.
const webhookAnswer = `{"channel": {"id": 0, "projectId": 21, "name": "hook", "status": "delivering",
	"pausedUntil": 0, "error": "", "rateLimit": {"mode": "default"}, "type": "webhook",
	"params": {"authMethod": "none", "url": "https://hook.test", "payload": null}}}`

func webhookPlan(name string) *webhookChannelModel {
	return &webhookChannelModel{
		channelModel: channelModel{
			ID:        types.StringNull(),
			ProjectID: types.StringValue("21"),
			Name:      types.StringValue(name),
			Status:    types.StringNull(),
			RateLimit: types.ObjectNull(rateLimitAttrTypes),
		},
		URL:     types.StringValue("https://hook.test"),
		Payload: types.StringNull(),
	}
}

func storedWebhook() *webhookChannelModel {
	m := webhookPlan("hook")
	m.ID = types.StringValue("7")
	m.Status = types.StringValue("delivering")
	return m
}

func webhookResource(c *client.Client) *channelResource[webhookChannelModel, api.WebhookParams, *webhookChannelModel] {
	return &channelResource[webhookChannelModel, api.WebhookParams, *webhookChannelModel]{kind: &webhookKind, client: c}
}

// TestModifyPlan_validatesOnTheServer pins how a plan asks the server about a
// channel it creates or changes (channelResource.ModifyPlan).
func TestModifyPlan_validatesOnTheServer(t *testing.T) {
	const (
		readPath   = "GET /internal/v1/projects/21/notification-channels/7"
		createPath = "POST /internal/v1/projects/21/notification-channels/validate"
		updatePath = "POST /internal/v1/projects/21/notification-channels/7/validate"
	)
	plan := func(t *testing.T, srv *plancheck.Server, state, planned *webhookChannelModel) []string {
		r := webhookResource(plancheck.Client(t, srv, true))
		diags := plancheck.ModifyPlan(t, r, state, planned)
		require.Empty(t, diags, "%v", diags)
		return srv.Paths()
	}

	t.Run("a create asks the create's route", func(t *testing.T) {
		srv := &plancheck.Server{Answers: []int{http.StatusOK}, OK: webhookAnswer}
		require.Equal(t, []string{createPath}, plan(t, srv, nil, webhookPlan("hook")))
	})

	// The read is for the settings the plan leaves to the server (updateRequest).
	t.Run("a change asks the update's route", func(t *testing.T) {
		srv := &plancheck.Server{Answers: []int{http.StatusOK}, OK: webhookAnswer}
		renamed := storedWebhook()
		renamed.Name = types.StringValue("renamed")
		require.Equal(t, []string{readPath, updatePath}, plan(t, srv, storedWebhook(), renamed))
	})

	// A changed project_id replaces the channel (RequiresReplace): the old
	// channel is not the new project's, and an update would be answered 404
	// and skipped.
	t.Run("a move to another project asks that project's create route", func(t *testing.T) {
		srv := &plancheck.Server{Answers: []int{http.StatusOK}, OK: webhookAnswer}
		moved := webhookPlan("hook")
		moved.ProjectID = types.StringValue("22")
		require.Equal(t, []string{"POST /internal/v1/projects/22/notification-channels/validate"},
			plan(t, srv, storedWebhook(), moved))
	})

	t.Run("an unchanged channel asks nothing", func(t *testing.T) {
		srv := &plancheck.Server{Answers: []int{http.StatusBadRequest}}
		require.Empty(t, plan(t, srv, storedWebhook(), storedWebhook()))
	})

	t.Run("a refusal fails the plan with the server's message", func(t *testing.T) {
		srv := &plancheck.Server{Answers: []int{http.StatusBadRequest}}
		r := webhookResource(plancheck.Client(t, srv, true))
		diags := plancheck.ModifyPlan(t, r, nil, webhookPlan("hook"))
		require.True(t, diags.HasError())
		require.Contains(t, diags.Errors()[0].Summary(), "refuses this webhook channel")
		require.Contains(t, diags.Errors()[0].Detail(), plancheck.Refusal)
	})
}
