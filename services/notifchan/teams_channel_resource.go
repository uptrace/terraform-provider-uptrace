package notifchan

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/uptrace/terraform/api"
	"github.com/uptrace/terraform/tfutil"
)

type teamsChannelModel struct {
	channelModel

	WebhookURL types.String `tfsdk:"webhook_url"`
}

var teamsKind = kind[teamsChannelModel, api.TeamsParams]{
	name:        "teams",
	description: "Manages an Uptrace Microsoft Teams notification channel.",
	attributes:  teamsAttributes,
	toAPI:       teamsToAPI,
	fromAPI:     teamsFromAPI,
}

func teamsAttributes() map[string]schema.Attribute {
	return map[string]schema.Attribute{
		"webhook_url": schema.StringAttribute{
			Required:    true,
			Sensitive:   true,
			Description: "Microsoft Teams webhook URL.",
		},
	}
}

func teamsToAPI(_ context.Context, m *teamsChannelModel) (api.TeamsParams, diag.Diagnostics) {
	//exhaustruct:enforce
	return api.TeamsParams{
		WebhookURL: m.WebhookURL.ValueString(),
	}, nil
}

func teamsFromAPI(p *api.TeamsParams, m *teamsChannelModel) diag.Diagnostics {
	m.WebhookURL = tfutil.PreserveIfEmpty(p.WebhookURL, m.WebhookURL)
	return nil
}
