package tfutil

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-log/tflog"

	"github.com/uptrace/terraform/client"
)

// ShouldCheckOnServer reports whether a plan asks the server to validate a
// resource: the provider's validate_on_plan allows it, the plan creates the
// resource or changes it (planned, the plan as ModifyPlan has shaped it,
// differs from the state), and no configured value is still unknown.
//
// A value another resource computes is unknown until that resource is
// written. Terraform plans the resource again before its apply, once the
// value is known, and the check runs then. An unchanged resource costs no
// request. It implements ADR-1543.
func ShouldCheckOnServer(c *client.Client, req resource.ModifyPlanRequest, planned tfsdk.Plan) bool {
	if c == nil || !c.ValidateOnPlan || req.Plan.Raw.IsNull() || !req.Config.Raw.IsFullyKnown() {
		return false
	}
	return req.State.Raw.IsNull() || !planned.Raw.Equal(req.State.Raw)
}

// PlansCreate reports whether the plan creates the resource, and so asks the
// create's validate route: the resource has no state, or the plan replaces it
// because a string attribute in forcesNew, each one marked RequiresReplace,
// differs from the state. A replacement asked as an update would name the old
// ID under the new parent, which the server answers 404, and CheckOnServer
// reads a 404 as a route not served: the create's rules, such as the new
// parent's limit, would never run.
//
// The attribute's own value is read because the framework hands a resource's
// ModifyPlan an empty resp.RequiresReplace; it adds what the attribute plan
// modifiers asked for only after ModifyPlan returns. A path that does not
// read appends its error to diags. It implements ADR-1543.
func PlansCreate(
	ctx context.Context, req resource.ModifyPlanRequest, planned tfsdk.Plan, diags *diag.Diagnostics,
	forcesNew ...path.Path,
) bool {
	if req.State.Raw.IsNull() {
		return true
	}
	for _, p := range forcesNew {
		var want, have types.String
		diags.Append(planned.GetAttribute(ctx, p, &want)...)
		diags.Append(req.State.GetAttribute(ctx, p, &have)...)
		if diags.HasError() {
			return false
		}
		if !want.Equal(have) {
			return true
		}
	}
	return false
}

// CheckOnServer calls validate, which sends the body the apply would send to
// the resource's validate route. The route answers what the save would store
// or its refusal, and stores nothing. what names the resource in a message,
// such as "Slack channel".
//
// A 400, a 409 for a limit the save would meet, or a 403 for a write this
// server's license does not allow, fails the plan with the server's message,
// so a resource the server would refuse stops the run before any resource is
// written. Any other 403 is about the caller, and only warns. An answer that
// the route is not served (client.IsRouteNotServed: a 404, a 405, or a 400
// route_param) is a server that predates the route, or a parent that is gone,
// and the apply meets the server's rules as before. A server that predates
// the org routes reads /orgs/validate as an org id and answers the 400. The
// call is retried as a read is
// (client.ReadOnlyCall), and any other failure only warns: the early answer is
// lost, and the apply still meets the server's rules.
func CheckOnServer(ctx context.Context, diags *diag.Diagnostics, what string, validate func(context.Context) error) {
	err := validate(client.ReadOnlyCall(ctx))
	switch {
	case err == nil:
	case client.IsRouteNotServed(err):
		tflog.Debug(ctx, "the server does not serve the validation of a "+what+"; the apply will check it",
			map[string]any{"answer": client.APIErrorMessage(err)})
	case client.IsBadRequest(err), client.IsConflict(err), client.IsLicenseRequired(err):
		diags.AddError("the server refuses this "+what,
			client.APIErrorMessage(err)+"\n\nThe server answered the plan's validation request, so no "+
				"resource has been changed. Fix the configuration, or set validate_on_plan = false "+
				"in the provider block if the server's validation is itself at fault.")
	default:
		diags.AddWarning("could not validate the "+what+" on the server",
			client.APIErrorMessage(err)+"\n\nThe apply will still be refused if the server refuses it.")
	}
}
