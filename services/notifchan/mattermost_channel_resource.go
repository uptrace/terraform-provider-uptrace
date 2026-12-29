package notifchan

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/uptrace/terraform/api"
	"github.com/uptrace/terraform/tfutil"
)

type mattermostChannelModel struct {
	channelModel

	WebhookURL types.String `tfsdk:"webhook_url"`
}

var mattermostKind = kind[mattermostChannelModel, api.MattermostParams]{
	name:        "mattermost",
	description: "Manages an Uptrace Mattermost notification channel.",
	attributes:  mattermostAttributes,
	toAPI:       mattermostToAPI,
	fromAPI:     mattermostFromAPI,
}

func mattermostAttributes() map[string]schema.Attribute {
	return map[string]schema.Attribute{
		"webhook_url": schema.StringAttribute{
			Required:    true,
			Sensitive:   true,
			Description: "Mattermost webhook URL.",
		},
	}
}

func mattermostToAPI(_ context.Context, m *mattermostChannelModel) (api.MattermostParams, diag.Diagnostics) {
	//exhaustruct:enforce
	return api.MattermostParams{
		WebhookURL: m.WebhookURL.ValueString(),
	}, nil
}

func mattermostFromAPI(p *api.MattermostParams, m *mattermostChannelModel) diag.Diagnostics {
	m.WebhookURL = tfutil.PreserveIfEmpty(p.WebhookURL, m.WebhookURL)
	return nil
}
