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

var (
	servicenowImpacts    = []string{"1", "2", "3"}
	servicenowUrgencies  = []string{"1", "2", "3"}
	servicenowSeverities = []string{"1", "2", "3", "4", "5"}
	servicenowNotifies   = []string{"1", "2"}
)

type servicenowChannelModel struct {
	channelModel

	URL         types.String `tfsdk:"url"`
	Username    types.String `tfsdk:"username"`
	Password    types.String `tfsdk:"password"`
	Category    types.String `tfsdk:"category"`
	Subcategory types.String `tfsdk:"subcategory"`
	Impact      types.String `tfsdk:"impact"`
	Urgency     types.String `tfsdk:"urgency"`
	Severity    types.String `tfsdk:"severity"`
	CallerID    types.String `tfsdk:"caller_id"`
	Group       types.String `tfsdk:"group"`
	AssignedTo  types.String `tfsdk:"assigned_to"`
	OpenedBy    types.String `tfsdk:"opened_by"`
	Notify      types.String `tfsdk:"notify"`
	DueDate     types.String `tfsdk:"due_date"`
}

var servicenowKind = kind[servicenowChannelModel, api.ServicenowParams]{
	name:        "servicenow",
	description: "Manages an Uptrace ServiceNow notification channel.",
	attributes:  servicenowAttributes,
	toAPI:       servicenowToAPI,
	fromAPI:     servicenowFromAPI,
}

func servicenowAttributes() map[string]schema.Attribute {
	return map[string]schema.Attribute{
		"url": schema.StringAttribute{
			Required:    true,
			Sensitive:   true,
			Description: "ServiceNow instance URL.",
		},
		"username": schema.StringAttribute{
			Required:    true,
			Description: "ServiceNow username.",
		},
		"password": schema.StringAttribute{
			Required:    true,
			Sensitive:   true,
			Description: "ServiceNow password.",
		},
		"category":    schema.StringAttribute{Optional: true, Description: "Incident category."},
		"subcategory": schema.StringAttribute{Optional: true, Description: "Incident subcategory."},
		"impact": schema.StringAttribute{
			Optional:    true,
			Description: "Incident impact (1, 2, or 3).",
			Validators:  []validator.String{stringvalidator.OneOf(servicenowImpacts...)},
		},
		"urgency": schema.StringAttribute{
			Optional:    true,
			Description: "Incident urgency (1, 2, or 3).",
			Validators:  []validator.String{stringvalidator.OneOf(servicenowUrgencies...)},
		},
		"severity": schema.StringAttribute{
			Optional:    true,
			Description: "Incident severity (1-5).",
			Validators:  []validator.String{stringvalidator.OneOf(servicenowSeverities...)},
		},
		"caller_id":   schema.StringAttribute{Optional: true, Description: "Caller ID."},
		"group":       schema.StringAttribute{Optional: true, Description: "Assignment group."},
		"assigned_to": schema.StringAttribute{Optional: true, Description: "Assigned to user."},
		"opened_by":   schema.StringAttribute{Optional: true, Description: "Opened by user."},
		"notify": schema.StringAttribute{
			Optional:    true,
			Description: "Notify setting (1 or 2).",
			Validators:  []validator.String{stringvalidator.OneOf(servicenowNotifies...)},
		},
		"due_date": schema.StringAttribute{Optional: true, Description: "Due date."},
	}
}

func servicenowToAPI(_ context.Context, m *servicenowChannelModel) (api.ServicenowParams, diag.Diagnostics) {
	//exhaustruct:enforce
	return api.ServicenowParams{
		URL:         m.URL.ValueString(),
		Username:    m.Username.ValueString(),
		Password:    m.Password.ValueString(),
		Category:    m.Category.ValueString(),
		Subcategory: m.Subcategory.ValueString(),
		Impact:      api.ServicenowImpact(m.Impact.ValueString()),
		Urgency:     api.ServicenowUrgency(m.Urgency.ValueString()),
		Severity:    api.ServicenowSeverity(m.Severity.ValueString()),
		CallerID:    m.CallerID.ValueString(),
		Group:       m.Group.ValueString(),
		AssignedTo:  m.AssignedTo.ValueString(),
		OpenedBy:    m.OpenedBy.ValueString(),
		Notify:      api.ServicenowNotify(m.Notify.ValueString()),
		DueDate:     m.DueDate.ValueString(),
	}, nil
}

func servicenowFromAPI(p *api.ServicenowParams, m *servicenowChannelModel) diag.Diagnostics {
	m.URL = tfutil.PreserveIfEmpty(p.URL, m.URL)
	m.Username = types.StringValue(p.Username)
	m.Password = tfutil.PreserveIfEmpty(p.Password, m.Password)
	m.Category = tfutil.StringFromPtr(&p.Category)
	m.Subcategory = tfutil.StringFromPtr(&p.Subcategory)
	m.Impact = tfutil.EnumToValue(&p.Impact)
	m.Urgency = tfutil.EnumToValue(&p.Urgency)
	m.Severity = tfutil.EnumToValue(&p.Severity)
	m.CallerID = tfutil.StringFromPtr(&p.CallerID)
	m.Group = tfutil.StringFromPtr(&p.Group)
	m.AssignedTo = tfutil.StringFromPtr(&p.AssignedTo)
	m.OpenedBy = tfutil.StringFromPtr(&p.OpenedBy)
	m.Notify = tfutil.EnumToValue(&p.Notify)
	m.DueDate = tfutil.StringFromPtr(&p.DueDate)
	return nil
}
