package notifchan

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringdefault"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/uptrace/terraform/api"
	"github.com/uptrace/terraform/tfutil"
)

var opsgeniePriorities = []string{"P1", "P2", "P3", "P4", "P5"}

type opsgenieChannelModel struct {
	channelModel

	APIKey   types.String `tfsdk:"api_key"`
	Priority types.String `tfsdk:"priority"`
	Provider types.String `tfsdk:"api_provider"`
	Endpoint types.String `tfsdk:"endpoint"`
}

var opsgenieKind = kind[opsgenieChannelModel, api.OpsgenieParams]{
	name:        "opsgenie",
	description: "Manages an Uptrace Opsgenie notification channel.",
	attributes:  opsgenieAttributes,
	toAPI:       opsgenieToAPI,
	fromAPI:     opsgenieFromAPI,
}

func opsgenieAttributes() map[string]schema.Attribute {
	return map[string]schema.Attribute{
		"api_key": schema.StringAttribute{
			Required:    true,
			Sensitive:   true,
			Description: "Opsgenie API key.",
		},
		"priority": schema.StringAttribute{
			Required:    true,
			Description: "Opsgenie alert priority (P1–P5).",
			Validators: []validator.String{
				stringvalidator.OneOf(opsgeniePriorities...),
			},
		},
		"api_provider": schema.StringAttribute{
			Optional:    true,
			Computed:    true,
			Default:     stringdefault.StaticString(string(api.OpsgenieProviderOpsgenie)),
			Description: "Alert API that receives the alerts: opsgenie (the default), jsm (Jira Service Management), or custom.",
			Validators: []validator.String{
				stringvalidator.OneOf(
					string(api.OpsgenieProviderOpsgenie),
					string(api.OpsgenieProviderJSM),
					string(api.OpsgenieProviderCustom),
				),
			},
		},
		"endpoint": schema.StringAttribute{
			Optional:    true,
			Description: "Alert API URL. Required when api_provider is custom; leave unset for opsgenie and jsm.",
		},
	}
}

func opsgenieToAPI(_ context.Context, m *opsgenieChannelModel) (api.OpsgenieParams, diag.Diagnostics) {
	//exhaustruct:enforce
	return api.OpsgenieParams{
		APIKey:   m.APIKey.ValueString(),
		Priority: api.OpsgeniePriority(m.Priority.ValueString()),
		Provider: api.OpsgenieProvider(m.Provider.ValueString()),
		Endpoint: m.Endpoint.ValueString(),
	}, nil
}

func opsgenieFromAPI(p *api.OpsgenieParams, m *opsgenieChannelModel) diag.Diagnostics {
	m.APIKey = tfutil.PreserveIfEmpty(p.APIKey, m.APIKey)
	m.Priority = types.StringValue(string(p.Priority))
	if p.Provider != "" {
		m.Provider = types.StringValue(string(p.Provider))
	}
	if p.Endpoint != "" {
		m.Endpoint = types.StringValue(p.Endpoint)
	} else {
		m.Endpoint = types.StringNull()
	}
	return nil
}
