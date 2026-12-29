package notifchan

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/uptrace/terraform/api"
	"github.com/uptrace/terraform/tfutil"
)

var slackAuthMethods = []string{"webhook", "token"}

type slackChannelModel struct {
	channelModel

	AuthMethod types.String `tfsdk:"auth_method"`
	WebhookURL types.String `tfsdk:"webhook_url"`
	Token      types.String `tfsdk:"token"`
	Channel    types.String `tfsdk:"channel"`
}

var slackKind = kind[slackChannelModel, api.SlackParams]{
	name:        "slack",
	description: "Manages an Uptrace Slack notification channel.",
	attributes:  slackAttributes,
	toAPI:       slackToAPI,
	fromAPI:     slackFromAPI,
	validate:    validateSlack,
}

func slackAttributes() map[string]schema.Attribute {
	return map[string]schema.Attribute{
		"auth_method": schema.StringAttribute{
			Required:    true,
			Description: "Authentication method: webhook or token.",
			Validators: []validator.String{
				stringvalidator.OneOf(slackAuthMethods...),
			},
		},
		"webhook_url": schema.StringAttribute{
			Optional:    true,
			Sensitive:   true,
			Description: "Slack webhook URL (required when auth_method is webhook).",
		},
		"token": schema.StringAttribute{
			Optional:    true,
			Sensitive:   true,
			Description: "Slack bot token (required when auth_method is token).",
		},
		"channel": schema.StringAttribute{
			Optional:    true,
			Description: "Slack channel or user (required when auth_method is token).",
		},
	}
}

// validateSlack holds the attributes to the ones auth_method takes.
func validateSlack(cfg *slackChannelModel, diags *diag.Diagnostics) {
	if cfg.AuthMethod.IsUnknown() || cfg.AuthMethod.IsNull() {
		return
	}
	switch cfg.AuthMethod.ValueString() {
	case "webhook":
		requireField(cfg.WebhookURL, path.Root("webhook_url"), `auth_method is "webhook"`, diags)
		forbidField(cfg.Token, path.Root("token"), `auth_method is "webhook"`, diags)
		forbidField(cfg.Channel, path.Root("channel"), `auth_method is "webhook"`, diags)
	case "token":
		requireField(cfg.Token, path.Root("token"), `auth_method is "token"`, diags)
		requireField(cfg.Channel, path.Root("channel"), `auth_method is "token"`, diags)
		forbidField(cfg.WebhookURL, path.Root("webhook_url"), `auth_method is "token"`, diags)
	}
}

func slackToAPI(_ context.Context, m *slackChannelModel) (api.SlackParams, diag.Diagnostics) {
	// The server requires every key; the ones the auth method does not use go
	// as empty strings.
	//exhaustruct:enforce
	return api.SlackParams{
		AuthMethod: api.SlackAuthMethod(m.AuthMethod.ValueString()),
		WebhookURL: m.WebhookURL.ValueString(),
		Token:      m.Token.ValueString(),
		Channel:    m.Channel.ValueString(),
	}, nil
}

func slackFromAPI(p *api.SlackParams, m *slackChannelModel) diag.Diagnostics {
	m.AuthMethod = tfutil.EnumToValue(&p.AuthMethod)
	m.WebhookURL = tfutil.PreserveIfEmpty(p.WebhookURL, m.WebhookURL)
	m.Token = tfutil.PreserveIfEmpty(p.Token, m.Token)
	m.Channel = tfutil.PreserveIfEmpty(p.Channel, m.Channel)
	return nil
}
