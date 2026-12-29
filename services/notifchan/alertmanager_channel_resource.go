package notifchan

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/uptrace/terraform/api"
)

type alertmanagerChannelModel struct {
	channelModel
	httpAuthModel

	URL types.String `tfsdk:"url"`
}

var alertmanagerKind = kind[alertmanagerChannelModel, api.AlertmanagerParams]{
	name:        "alertmanager",
	description: "Manages an Uptrace Alertmanager notification channel.",
	attributes:  alertmanagerAttributes,
	toAPI:       alertmanagerToAPI,
	fromAPI:     alertmanagerFromAPI,
	validate:    (*alertmanagerChannelModel).validateHTTPAuth,
}

func alertmanagerAttributes() map[string]schema.Attribute {
	attrs := map[string]schema.Attribute{
		"url": schema.StringAttribute{
			Required:    true,
			Description: "Alertmanager API endpoint URL.",
		},
	}
	addHTTPAuthAttributes(attrs, "")
	return attrs
}

func alertmanagerToAPI(_ context.Context, m *alertmanagerChannelModel) (api.AlertmanagerParams, diag.Diagnostics) {
	//exhaustruct:enforce
	return api.AlertmanagerParams{
		HTTPAuth: m.httpAuth(),
		URL:      m.URL.ValueString(),
	}, nil
}

func alertmanagerFromAPI(p *api.AlertmanagerParams, m *alertmanagerChannelModel) diag.Diagnostics {
	m.URL = types.StringValue(p.URL)
	m.applyHTTPAuth(p.HTTPAuth)
	return nil
}
