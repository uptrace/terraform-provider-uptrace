package org

import (
	"context"
	"strconv"

	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/float64planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-log/tflog"

	"github.com/uptrace/terraform/api"
	"github.com/uptrace/terraform/client"
	"github.com/uptrace/terraform/tfutil"
)

var (
	_ resource.Resource                = &OrgResource{}
	_ resource.ResourceWithConfigure   = &OrgResource{}
	_ resource.ResourceWithImportState = &OrgResource{}
	_ resource.ResourceWithModifyPlan  = &OrgResource{}
)

// OrgResource manages an Uptrace organization.
type OrgResource struct {
	client *client.Client
}

type orgModel struct {
	ID     types.String  `tfsdk:"id"`
	Name   types.String  `tfsdk:"name"`
	Budget types.Float64 `tfsdk:"budget"`
}

func NewOrgResource() resource.Resource {
	return &OrgResource{}
}

func (r *OrgResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_org"
}

func (r *OrgResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Computed:    true,
				Description: "Organization ID.",
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.UseStateForUnknown(),
				},
			},
			"name": schema.StringAttribute{
				Required:    true,
				Description: "Organization name.",
				Validators: []validator.String{
					stringvalidator.UTF8LengthBetween(1, 255),
					tfutil.TrimmedNameValidator{},
				},
			},
			"budget": schema.Float64Attribute{
				Optional:    true,
				Computed:    true,
				Description: "Organization budget. Defaults to the system default when omitted during creation. Removing this attribute after setting it keeps the current API budget.",
				PlanModifiers: []planmodifier.Float64{
					float64planmodifier.UseStateForUnknown(),
				},
			},
		},
	}
}

func (r *OrgResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.client = tfutil.FromProviderData[client.Client](req.ProviderData, &resp.Diagnostics)
}

// ModifyPlan asks the server whether it would save the org the plan creates
// or changes (tfutil.CheckPlanOnServer): the create's rules, or the update's
// and, when the budget changes, the budget's. A new org's budget is not asked
// about: the budget route needs the org, which the apply creates first. It
// implements ADR-1551.
func (r *OrgResource) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	tfutil.CheckPlanOnServer(ctx, r.client, req, resp, tfutil.ServerCheck[orgModel]{
		Create: func(ctx context.Context, plan *orgModel) ([]tfutil.ServerCall, diag.Diagnostics) {
			return []tfutil.ServerCall{{What: "org", Send: func(ctx context.Context) error {
				_, err := r.client.API.ValidateOrgCreate(ctx, orgCreateRequest(plan))
				return err
			}}}, nil
		},
		Update: func(ctx context.Context, plan, state *orgModel) ([]tfutil.ServerCall, diag.Diagnostics) {
			var diags diag.Diagnostics
			orgID, err := strconv.ParseUint(state.ID.ValueString(), 10, 64)
			if err != nil {
				diags.AddError("invalid org ID", err.Error())
				return nil, diags
			}
			calls := []tfutil.ServerCall{{What: "org", Send: func(ctx context.Context) error {
				_, err := r.client.API.ValidateOrgUpdate(ctx, api.ValidateOrgUpdateRequest{OrgID: orgID},
					orgUpdateRequest(plan))
				return err
			}}}
			if budgetChanges(plan, state) {
				calls = append(calls, tfutil.ServerCall{What: "org budget", Send: func(ctx context.Context) error {
					_, err := r.client.API.ValidateOrgBudgetUpdate(ctx, api.ValidateOrgBudgetUpdateRequest{OrgID: orgID},
						orgBudgetRequest(plan))
					return err
				}})
			}
			return calls, diags
		},
	})
}

// orgCreateRequest is the body Create sends for plan, and ModifyPlan asks the
// create's validate route with.
func orgCreateRequest(plan *orgModel) api.OrgCreateRequest {
	return api.OrgCreateRequest{Name: plan.Name.ValueString()}
}

// orgUpdateRequest is the body Update sends for plan, and ModifyPlan asks the
// update's validate route with.
func orgUpdateRequest(plan *orgModel) api.OrgUpdateRequest {
	return api.OrgUpdateRequest{Name: plan.Name.ValueString()}
}

// orgBudgetRequest is the body of the budget write that follows a create or an
// update, and of its validate route.
func orgBudgetRequest(plan *orgModel) api.OrgUpdateBudgetRequest {
	return api.OrgUpdateBudgetRequest{Budget: plan.Budget.ValueFloat64()}
}

// budgetChanges reports whether an update of state to plan writes the budget:
// the configuration sets one that differs from the state's.
func budgetChanges(plan, state *orgModel) bool {
	return !plan.Budget.IsNull() && !plan.Budget.IsUnknown() && !plan.Budget.Equal(state.Budget)
}

func (r *OrgResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan orgModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}

	tflog.Info(ctx, "creating org", map[string]any{"name": plan.Name.ValueString()})

	out, err := r.client.API.CreateOrg(ctx, orgCreateRequest(&plan))
	if err != nil {
		tfutil.AddAPIError(&resp.Diagnostics, "create org failed", err)
		return
	}
	org := out.Org

	// The create request takes no budget: a configured one is a second call.
	if !plan.Budget.IsNull() && !plan.Budget.IsUnknown() {
		budgetOut, err := r.client.API.UpdateOrgBudget(ctx, api.UpdateOrgBudgetRequest{OrgID: org.ID}, orgBudgetRequest(&plan))
		if err != nil {
			// The org exists: keep it in state so the next apply retries the budget.
			orgToModel(&org, &plan)
			resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
			tfutil.AddAPIError(&resp.Diagnostics, "set org budget failed", err)
			return
		}
		org = budgetOut.Org
	}

	orgToModel(&org, &plan)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *OrgResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state orgModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	orgID, err := strconv.ParseUint(state.ID.ValueString(), 10, 64)
	if err != nil {
		resp.Diagnostics.AddError("invalid org ID", err.Error())
		return
	}

	out, err := r.client.API.GetOrg(ctx, api.GetOrgRequest{OrgID: orgID})
	if err != nil {
		if client.IsNotFound(err) {
			resp.State.RemoveResource(ctx)
			return
		}
		tfutil.AddAPIError(&resp.Diagnostics, "read org failed", err)
		return
	}

	orgToModel(&out.Org, &state)
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *OrgResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state orgModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	orgID, err := strconv.ParseUint(plan.ID.ValueString(), 10, 64)
	if err != nil {
		resp.Diagnostics.AddError("invalid org ID", err.Error())
		return
	}

	tflog.Info(ctx, "updating org", map[string]any{"id": plan.ID.ValueString()})

	out, err := r.client.API.UpdateOrg(ctx, api.UpdateOrgRequest{OrgID: orgID}, orgUpdateRequest(&plan))
	if err != nil {
		tfutil.AddAPIError(&resp.Diagnostics, "update org failed", err)
		return
	}
	org := out.Org

	if budgetChanges(&plan, &state) {
		budgetOut, err := r.client.API.UpdateOrgBudget(ctx, api.UpdateOrgBudgetRequest{OrgID: orgID}, orgBudgetRequest(&plan))
		if err != nil {
			tfutil.AddAPIError(&resp.Diagnostics, "update org budget failed", err)
			return
		}
		org = budgetOut.Org
	}

	orgToModel(&org, &plan)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *OrgResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state orgModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	orgID, err := strconv.ParseUint(state.ID.ValueString(), 10, 64)
	if err != nil {
		resp.Diagnostics.AddError("invalid org ID", err.Error())
		return
	}

	tflog.Info(ctx, "deleting org", map[string]any{"id": state.ID.ValueString()})

	_, err = r.client.API.DeleteOrg(ctx, api.DeleteOrgRequest{OrgID: orgID})
	if err != nil && !client.IsNotFound(err) {
		tfutil.AddAPIError(&resp.Diagnostics, "delete org failed", err)
	}
}

func (r *OrgResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resource.ImportStatePassthroughID(ctx, path.Root("id"), req, resp)
}

func orgToModel(org *api.Org, m *orgModel) {
	m.ID = types.StringValue(strconv.FormatUint(org.ID, 10))
	m.Name = types.StringValue(org.Name)
	m.Budget = types.Float64Value(org.Budget)
}
