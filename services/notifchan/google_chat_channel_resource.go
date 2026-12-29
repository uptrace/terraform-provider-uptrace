package notifchan

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/uptrace/terraform/api"
	"github.com/uptrace/terraform/tfutil"
)

type googleChatChannelModel struct {
	channelModel

	WebhookURL types.String `tfsdk:"webhook_url"`
}

var googleChatKind = kind[googleChatChannelModel, api.GoogleChatParams]{
	name:        "google_chat",
	description: "Manages an Uptrace Google Chat notification channel.",
	attributes:  googleChatAttributes,
	toAPI:       googleChatToAPI,
	fromAPI:     googleChatFromAPI,
}

func googleChatAttributes() map[string]schema.Attribute {
	return map[string]schema.Attribute{
		"webhook_url": schema.StringAttribute{
			Required:    true,
			Sensitive:   true,
			Description: "Google Chat webhook URL.",
		},
	}
}

func googleChatToAPI(_ context.Context, m *googleChatChannelModel) (api.GoogleChatParams, diag.Diagnostics) {
	//exhaustruct:enforce
	return api.GoogleChatParams{
		WebhookURL: m.WebhookURL.ValueString(),
	}, nil
}

func googleChatFromAPI(p *api.GoogleChatParams, m *googleChatChannelModel) diag.Diagnostics {
	m.WebhookURL = tfutil.PreserveIfEmpty(p.WebhookURL, m.WebhookURL)
	return nil
}
