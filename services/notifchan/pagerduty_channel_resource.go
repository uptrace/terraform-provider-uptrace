package notifchan

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/uptrace/terraform/api"
	"github.com/uptrace/terraform/tfutil"
)

var pagerdutySeverities = []string{"critical", "error", "warning", "info"}

type pagerdutyChannelModel struct {
	channelModel

	RoutingKey types.String `tfsdk:"routing_key"`
	Severity   types.String `tfsdk:"severity"`
}

var pagerdutyKind = kind[pagerdutyChannelModel, api.PagerdutyParams]{
	name:        "pagerduty",
	description: "Manages an Uptrace PagerDuty notification channel.",
	attributes:  pagerdutyAttributes,
	toAPI:       pagerdutyToAPI,
	fromAPI:     pagerdutyFromAPI,
}

func pagerdutyAttributes() map[string]schema.Attribute {
	return map[string]schema.Attribute{
		"routing_key": schema.StringAttribute{
			Required:    true,
			Sensitive:   true,
			Description: "PagerDuty routing key.",
		},
		"severity": schema.StringAttribute{
			Required:    true,
			Description: "PagerDuty severity: critical, error, warning, or info.",
			Validators: []validator.String{
				stringvalidator.OneOf(pagerdutySeverities...),
			},
		},
	}
}

func pagerdutyToAPI(_ context.Context, m *pagerdutyChannelModel) (api.PagerdutyParams, diag.Diagnostics) {
	//exhaustruct:enforce
	return api.PagerdutyParams{
		RoutingKey: m.RoutingKey.ValueString(),
		Severity:   api.PagerdutySeverity(m.Severity.ValueString()),
	}, nil
}

func pagerdutyFromAPI(p *api.PagerdutyParams, m *pagerdutyChannelModel) diag.Diagnostics {
	m.RoutingKey = tfutil.PreserveIfEmpty(p.RoutingKey, m.RoutingKey)
	m.Severity = types.StringValue(string(p.Severity))
	return nil
}
