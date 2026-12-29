package notifchan

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/uptrace/terraform/api"
	"github.com/uptrace/terraform/tfutil"
)

type incidentioChannelModel struct {
	channelModel

	URL    types.String `tfsdk:"url"`
	APIKey types.String `tfsdk:"api_key"`
}

var incidentioKind = kind[incidentioChannelModel, api.IncidentioParams]{
	name:        "incidentio",
	description: "Manages an Uptrace incident.io notification channel.",
	attributes:  incidentioAttributes,
	toAPI:       incidentioToAPI,
	fromAPI:     incidentioFromAPI,
}

func incidentioAttributes() map[string]schema.Attribute {
	return map[string]schema.Attribute{
		"url": schema.StringAttribute{
			Required:    true,
			Description: "Alert Events V2 endpoint URL.",
		},
		"api_key": schema.StringAttribute{
			Required:    true,
			Sensitive:   true,
			Description: "incident.io API key.",
		},
	}
}

func incidentioToAPI(_ context.Context, m *incidentioChannelModel) (api.IncidentioParams, diag.Diagnostics) {
	//exhaustruct:enforce
	return api.IncidentioParams{
		URL:    m.URL.ValueString(),
		APIKey: m.APIKey.ValueString(),
	}, nil
}

func incidentioFromAPI(p *api.IncidentioParams, m *incidentioChannelModel) diag.Diagnostics {
	m.URL = types.StringValue(p.URL)
	m.APIKey = tfutil.PreserveIfEmpty(p.APIKey, m.APIKey)
	return nil
}
