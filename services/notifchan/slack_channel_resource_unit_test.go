package notifchan

import (
	"context"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/stretchr/testify/require"

	"github.com/uptrace/terraform/api"
)

// --- builder ---

func TestSlackToAPI_webhookAuth(t *testing.T) {
	m := &slackChannelModel{
		channelModel: channelModel{Name: types.StringValue("acc")},
		AuthMethod:   types.StringValue("webhook"),
		WebhookURL:   types.StringValue("https://hooks.slack.com/X"),
		Token:        types.StringNull(),
		Channel:      types.StringNull(),
	}
	p, diags := slackToAPI(context.Background(), m)
	require.False(t, diags.HasError(), "unexpected errors: %v", diags)
	require.Equal(t, api.SlackAuthMethod("webhook"), p.AuthMethod)
	require.Equal(t, "https://hooks.slack.com/X", p.WebhookURL)
	// The server requires every key: the unused ones go as empty strings.
	require.Empty(t, p.Token)
	require.Empty(t, p.Channel)
}

func TestSlackToAPI_tokenAuth(t *testing.T) {
	m := &slackChannelModel{
		channelModel: channelModel{Name: types.StringValue("acc")},
		AuthMethod:   types.StringValue("token"),
		WebhookURL:   types.StringNull(),
		Token:        types.StringValue("xoxb-t"),
		Channel:      types.StringValue("#alerts"),
	}
	p, diags := slackToAPI(context.Background(), m)
	require.False(t, diags.HasError())
	require.Empty(t, p.WebhookURL, "webhook_url goes empty for token auth")
	require.Equal(t, "xoxb-t", p.Token)
	require.Equal(t, "#alerts", p.Channel)
}

// --- apply ---

// Slack's auth_method is echoed by the API; webhook_url/token/channel are
// Sensitive and the backend may return them empty. slackFromAPI must
// preserve the prior state value in that case so the user's input doesn't
// disappear from state on refresh.
func TestSlackFromAPI_preservesRedactedSensitiveValues(t *testing.T) {
	dst := &slackChannelModel{
		Token:   types.StringValue("xoxb-prior"),
		Channel: types.StringValue("#prior"),
	}
	// WebhookURL, Token and Channel are redacted as empty strings.
	diags := applyServed(t, &slackKind, api.SlackParams{AuthMethod: api.SlackAuthMethodToken}, dst)
	require.False(t, diags.HasError(), "unexpected errors: %v", diags)
	require.Equal(t, "token", dst.AuthMethod.ValueString())
	require.Equal(t, "xoxb-prior", dst.Token.ValueString(), "redacted token must fall back to prior")
	require.Equal(t, "#prior", dst.Channel.ValueString(), "redacted channel must fall back to prior")
}

// --- ValidateConfig (conditional auth_method) ---

func TestSlackKind_validate_webhookAuth(t *testing.T) {
	tests := []struct {
		name  string
		model slackChannelModel
		ok    bool
	}{
		{
			"webhook auth needs webhook_url",
			slackChannelModel{
				AuthMethod: types.StringValue("webhook"),
				WebhookURL: types.StringNull(),
			},
			false,
		},
		{
			"webhook auth forbids token",
			slackChannelModel{
				AuthMethod: types.StringValue("webhook"),
				WebhookURL: types.StringValue("u"),
				Token:      types.StringValue("t"),
			},
			false,
		},
		{
			"webhook auth ok",
			slackChannelModel{
				AuthMethod: types.StringValue("webhook"),
				WebhookURL: types.StringValue("u"),
			},
			true,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var diags diag.Diagnostics
			slackKind.validate(&tc.model, &diags)
			require.Equal(t, !tc.ok, diags.HasError())
		})
	}
}

func TestSlackKind_validate_tokenAuth(t *testing.T) {
	tests := []struct {
		name  string
		model slackChannelModel
		ok    bool
	}{
		{
			"token auth needs token+channel",
			slackChannelModel{
				AuthMethod: types.StringValue("token"),
				Token:      types.StringNull(),
				Channel:    types.StringNull(),
			},
			false,
		},
		{
			"token auth forbids webhook_url",
			slackChannelModel{
				AuthMethod: types.StringValue("token"),
				Token:      types.StringValue("t"),
				Channel:    types.StringValue("#c"),
				WebhookURL: types.StringValue("u"),
			},
			false,
		},
		{
			"token auth ok",
			slackChannelModel{
				AuthMethod: types.StringValue("token"),
				Token:      types.StringValue("t"),
				Channel:    types.StringValue("#c"),
			},
			true,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var diags diag.Diagnostics
			slackKind.validate(&tc.model, &diags)
			require.Equal(t, !tc.ok, diags.HasError())
		})
	}
}
