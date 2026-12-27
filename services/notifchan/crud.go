package notifchan

import (
	"context"
	"encoding/json"
	"strconv"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-log/tflog"

	"github.com/uptrace/terraform/api"
	"github.com/uptrace/terraform/client"
	"github.com/uptrace/terraform/tfutil"
)

// channelCRUD bundles the per-type hooks that vary across channel resources.
// The shared CRUD helpers drive every backend call through it so each
// typed resource only provides its schema, model, builder, and mapper.
type channelCRUD[M any] struct {
	TypeName  string // e.g. "slack_channel" — only used in log/error messages
	ProjectID func(*M) types.String
	ID        func(*M) types.String
	Name      func(*M) types.String
	Build     func(context.Context, *M) (*channelRequest, diag.Diagnostics)
	Apply     func(context.Context, *channelResponse, *M) diag.Diagnostics

	// KeepUnstated copies into an update's body the settings of the stored
	// channel that the plan leaves to the server. It is nil for a type whose
	// attributes state every param.
	KeepUnstated func(stored *channelResponse, plan *M, body *channelRequest) error
}

// channelRequest is a channel create or update body: the fields every type
// shares, the type, and that type's params. Each resource fills Params with
// its generated params struct, so the body names only keys the spec lists.
type channelRequest struct {
	Name      string                            `json:"name"`
	RateLimit *api.NotificationChannelRateLimit `json:"rateLimit,omitzero"`
	Type      string                            `json:"type"`
	Params    any                               `json:"params"`
}

// channelResponse is a channel as the server returns it: the shared fields,
// the type, and the type's params left raw for the resource to decode.
type channelResponse struct {
	api.BaseNotificationChannel
	Type   string          `json:"type"`
	Params json.RawMessage `json:"params"`
}

// toAPI converts the body to the generated union through its JSON form, so
// one builder serves every transport.
func (r *channelRequest) toAPI() (*api.NotificationChannelRequest, error) {
	b, err := json.Marshal(r)
	if err != nil {
		return nil, err
	}
	out := new(api.NotificationChannelRequest)
	if err := json.Unmarshal(b, out); err != nil {
		return nil, err
	}
	return out, nil
}

// channelFromAPI decodes the union the server answered with.
func channelFromAPI(ch *api.NotificationChannel) (*channelResponse, error) {
	b, err := json.Marshal(ch)
	if err != nil {
		return nil, err
	}
	out := new(channelResponse)
	if err := json.Unmarshal(b, out); err != nil {
		return nil, err
	}
	return out, nil
}

// applyAPI decodes ch and hands it to the resource's Apply hook.
func applyAPI[M any](ctx context.Context, h channelCRUD[M], ch *api.NotificationChannel, m *M) diag.Diagnostics {
	var diags diag.Diagnostics
	resp, err := channelFromAPI(ch)
	if err != nil {
		diags.AddError("failed to decode "+h.TypeName, err.Error())
		return diags
	}
	diags.Append(h.Apply(ctx, resp, m)...)
	return diags
}

// buildAPI runs the resource's Build hook and converts its body.
func buildAPI[M any](ctx context.Context, h channelCRUD[M], m *M) (*api.NotificationChannelRequest, diag.Diagnostics) {
	body, diags := h.Build(ctx, m)
	if diags.HasError() {
		return nil, diags
	}
	out, err := body.toAPI()
	if err != nil {
		diags.AddError("failed to encode "+h.TypeName, err.Error())
		return nil, diags
	}
	return out, diags
}

// updateAPI converts the body of an update. The server replaces the params with
// the body's, so when the type has settings that a plan can leave to the server
// it reads the channel first and sends those back as they are stored.
func updateAPI[M any](
	ctx context.Context, c *client.Client, h channelCRUD[M], projectID uint32, channelID uint64, plan *M, body *channelRequest,
) (*api.NotificationChannelRequest, error) {
	if h.KeepUnstated != nil {
		out, err := c.API.GetNotificationChannel(ctx, api.GetNotificationChannelRequest{ProjectID: projectID, ChannelID: channelID})
		if err != nil {
			return nil, err
		}
		stored, err := channelFromAPI(&out.Channel)
		if err != nil {
			return nil, err
		}
		if err := h.KeepUnstated(stored, plan, body); err != nil {
			return nil, err
		}
	}
	return body.toAPI()
}

func channelCreate[M any](ctx context.Context, c *client.Client, plan *M, h channelCRUD[M]) diag.Diagnostics {
	var diags diag.Diagnostics

	projectID64, err := strconv.ParseUint(h.ProjectID(plan).ValueString(), 10, 32)
	if err != nil {
		diags.AddError("invalid project_id", err.Error())
		return diags
	}
	projectID := uint32(projectID64)

	body, d := buildAPI(ctx, h, plan)
	diags.Append(d...)
	if diags.HasError() {
		return diags
	}

	tflog.Info(ctx, "creating "+h.TypeName, map[string]any{
		"project_id": h.ProjectID(plan).ValueString(),
		"name":       h.Name(plan).ValueString(),
	})

	out, err := c.API.CreateNotificationChannel(ctx, api.CreateNotificationChannelRequest{ProjectID: projectID}, *body)
	if err != nil {
		tfutil.AddAPIError(&diags, "create "+h.TypeName+" failed", err)
		return diags
	}

	diags.Append(applyAPI(ctx, h, &out.Channel, plan)...)
	return diags
}

// channelRead returns removeResource=true when the backend reports the
// resource is gone (404 / 403). The caller should remove it from state.
func channelRead[M any](ctx context.Context, c *client.Client, state *M, h channelCRUD[M]) (removeResource bool, diags diag.Diagnostics) {
	projectID64, err := strconv.ParseUint(h.ProjectID(state).ValueString(), 10, 32)
	if err != nil {
		diags.AddError("invalid project_id", err.Error())
		return false, diags
	}
	projectID := uint32(projectID64)
	channelID, err := strconv.ParseUint(h.ID(state).ValueString(), 10, 64)
	if err != nil {
		diags.AddError("invalid channel ID", err.Error())
		return false, diags
	}

	out, err := c.API.GetNotificationChannel(ctx, api.GetNotificationChannelRequest{ProjectID: projectID, ChannelID: channelID})
	if err != nil {
		if client.IsNotFound(err) {
			return true, diags
		}
		tfutil.AddAPIError(&diags, "read "+h.TypeName+" failed", err)
		return false, diags
	}

	diags.Append(applyAPI(ctx, h, &out.Channel, state)...)
	return false, diags
}

func channelUpdate[M any](ctx context.Context, c *client.Client, plan *M, h channelCRUD[M]) diag.Diagnostics {
	var diags diag.Diagnostics

	projectID64, err := strconv.ParseUint(h.ProjectID(plan).ValueString(), 10, 32)
	if err != nil {
		diags.AddError("invalid project_id", err.Error())
		return diags
	}
	projectID := uint32(projectID64)
	channelID, err := strconv.ParseUint(h.ID(plan).ValueString(), 10, 64)
	if err != nil {
		diags.AddError("invalid channel ID", err.Error())
		return diags
	}

	built, d := h.Build(ctx, plan)
	diags.Append(d...)
	if diags.HasError() {
		return diags
	}
	body, err := updateAPI(ctx, c, h, projectID, channelID, plan, built)
	if err != nil {
		tfutil.AddAPIError(&diags, "update "+h.TypeName+" failed", err)
		return diags
	}

	tflog.Info(ctx, "updating "+h.TypeName, map[string]any{"id": h.ID(plan).ValueString()})

	out, err := c.API.UpdateNotificationChannel(ctx, api.UpdateNotificationChannelRequest{ProjectID: projectID, ChannelID: channelID}, *body)
	if err != nil {
		tfutil.AddAPIError(&diags, "update "+h.TypeName+" failed", err)
		return diags
	}

	diags.Append(applyAPI(ctx, h, &out.Channel, plan)...)
	return diags
}

// channelModifyPlan asks the server's validate route about a channel the plan
// creates or changes, with the body the apply would send (buildAPI, and
// updateAPI for an update). A create, a replacement included, asks the create's
// route. A refusal fails the plan (tfutil.CheckPlanOnServer). The route sends no
// test message, so an address or a token the vendor refuses is still refused
// only by the apply. It implements ADR-1551.
func channelModifyPlan[M any](
	ctx context.Context, c *client.Client, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse, h channelCRUD[M],
) {
	what := strings.ReplaceAll(h.TypeName, "_", " ")
	parseProjectID := func(plan *M) (uint32, diag.Diagnostics) {
		var diags diag.Diagnostics
		projectID, err := strconv.ParseUint(h.ProjectID(plan).ValueString(), 10, 32)
		if err != nil {
			diags.AddError("invalid project_id", err.Error())
		}
		return uint32(projectID), diags
	}
	tfutil.CheckPlanOnServer(ctx, c, req, resp, tfutil.ServerCheck[M]{
		ForcesNew: []path.Path{path.Root("project_id")},
		Create: func(ctx context.Context, plan *M) ([]tfutil.ServerCall, diag.Diagnostics) {
			projectID, diags := parseProjectID(plan)
			if diags.HasError() {
				return nil, diags
			}
			body, d := buildAPI(ctx, h, plan)
			diags.Append(d...)
			if diags.HasError() {
				return nil, diags
			}
			return []tfutil.ServerCall{{What: what, Send: func(ctx context.Context) error {
				_, err := c.API.ValidateNotificationChannelCreate(ctx,
					api.ValidateNotificationChannelCreateRequest{ProjectID: projectID}, *body)
				return err
			}}}, diags
		},
		Update: func(ctx context.Context, plan, state *M) ([]tfutil.ServerCall, diag.Diagnostics) {
			projectID, diags := parseProjectID(plan)
			if diags.HasError() {
				return nil, diags
			}
			built, d := h.Build(ctx, plan)
			diags.Append(d...)
			if diags.HasError() {
				return nil, diags
			}
			channelID, err := strconv.ParseUint(h.ID(state).ValueString(), 10, 64)
			if err != nil {
				diags.AddError("invalid channel ID", err.Error())
				return nil, diags
			}
			return []tfutil.ServerCall{{What: what, Send: func(ctx context.Context) error {
				body, err := updateAPI(ctx, c, h, projectID, channelID, plan, built)
				if err != nil {
					return err
				}
				_, err = c.API.ValidateNotificationChannelUpdate(ctx,
					api.ValidateNotificationChannelUpdateRequest{ProjectID: projectID, ChannelID: channelID}, *body)
				return err
			}}}, diags
		},
	})
}

func channelDelete[M any](ctx context.Context, c *client.Client, state *M, h channelCRUD[M]) diag.Diagnostics {
	var diags diag.Diagnostics

	projectID64, err := strconv.ParseUint(h.ProjectID(state).ValueString(), 10, 32)
	if err != nil {
		diags.AddError("invalid project_id", err.Error())
		return diags
	}
	projectID := uint32(projectID64)
	channelID, err := strconv.ParseUint(h.ID(state).ValueString(), 10, 64)
	if err != nil {
		diags.AddError("invalid channel ID", err.Error())
		return diags
	}

	tflog.Info(ctx, "deleting "+h.TypeName, map[string]any{"id": h.ID(state).ValueString()})

	_, err = c.API.DeleteNotificationChannel(ctx, api.DeleteNotificationChannelRequest{ProjectID: projectID, ChannelID: channelID})
	if err != nil && !client.IsNotFound(err) {
		tfutil.AddAPIError(&diags, "delete "+h.TypeName+" failed", err)
	}
	return diags
}
