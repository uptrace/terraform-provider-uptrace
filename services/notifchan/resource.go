package notifchan

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"strconv"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-log/tflog"

	"github.com/uptrace/terraform/api"
	"github.com/uptrace/terraform/client"
	"github.com/uptrace/terraform/tfutil"
)

// kind is what one channel type adds to the resource that every type shares: its
// attributes, and how its model M maps to its generated params P.
type kind[M, P any] struct {
	// name is the type in the API, and it names the resource: "slack" is served
	// by uptrace_slack_channel.
	name string
	// description is the first sentences of the resource's description.
	description string
	attributes  func() map[string]schema.Attribute

	// toAPI builds the params of a create or an update. The server replaces the
	// params with them, so a param that this left out would be cleared without a
	// trace in the plan: the literal states //exhaustruct:enforce, which fails the
	// lint when the contract gains one.
	toAPI func(context.Context, *M) (P, diag.Diagnostics)
	// fromAPI writes the served params into the model, which still holds the prior
	// plan or state, its shared attributes included.
	fromAPI func(*P, *M) diag.Diagnostics

	// validate checks the rules that span attributes. It is nil for a type
	// without one.
	validate func(cfg *M, diags *diag.Diagnostics)
	// keepUnstated copies into an update's params the settings of the stored
	// channel that the plan leaves to the server. It is nil for a type whose
	// attributes state every param.
	keepUnstated func(stored *P, plan *M, params *P)
}

// typeName names the resource in logs and diagnostics, such as "slack_channel".
func (k *kind[M, P]) typeName() string { return k.name + "_channel" }

// modelPtr is a pointer to a channel model, which embeds channelModel.
type modelPtr[M any] interface {
	*M
	channel() *channelModel
}

// channelResource is the resource of every channel type. The kind holds what
// differs.
type channelResource[M, P any, PM modelPtr[M]] struct {
	kind   *kind[M, P]
	client *client.Client
}

type fullResource interface {
	resource.ResourceWithConfigure
	resource.ResourceWithValidateConfig
	resource.ResourceWithModifyPlan
	resource.ResourceWithImportState
	resource.ResourceWithUpgradeState
}

var _ fullResource = (*channelResource[slackChannelModel, api.SlackParams, *slackChannelModel])(nil)

func newResource[M, P any, PM modelPtr[M]](k *kind[M, P]) func() resource.Resource {
	return func() resource.Resource { return &channelResource[M, P, PM]{kind: k} }
}

func (r *channelResource[M, P, PM]) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_" + r.kind.typeName()
}

func (r *channelResource[M, P, PM]) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	attrs := sharedAttributes()
	maps.Copy(attrs, r.kind.attributes())
	resp.Schema = schema.Schema{
		Version: channelSchemaVersion,
		Description: r.kind.description +
			" Requires an app version that serves `/internal/v1/projects/{project_id}/routing-rules`.",
		Attributes: attrs,
	}
}

func (r *channelResource[M, P, PM]) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.client = tfutil.FromProviderData[client.Client](req.ProviderData, &resp.Diagnostics)
}

func (r *channelResource[M, P, PM]) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	if r.kind.validate == nil {
		return
	}
	var cfg M
	resp.Diagnostics.Append(req.Config.Get(ctx, &cfg)...)
	if resp.Diagnostics.HasError() {
		return
	}
	r.kind.validate(&cfg, &resp.Diagnostics)
}

// ModifyPlan asks the server's validate route about a channel the plan creates
// or changes, with the body the apply would send (request, and updateRequest for
// an update). A create, a replacement included, asks the create's route. A
// refusal fails the plan (tfutil.CheckPlanOnServer). The route sends no test
// message, so an address or a token the vendor refuses is still refused only by
// the apply. It implements ADR-1551.
func (r *channelResource[M, P, PM]) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	what := strings.ReplaceAll(r.kind.typeName(), "_", " ")
	tfutil.CheckPlanOnServer(ctx, r.client, req, resp, tfutil.ServerCheck[M]{
		ForcesNew: []path.Path{path.Root("project_id")},
		Create: func(ctx context.Context, plan *M) ([]tfutil.ServerCall, diag.Diagnostics) {
			var diags diag.Diagnostics
			projectID := PM(plan).channel().parseProjectID(&diags)
			if diags.HasError() {
				return nil, diags
			}
			built, d := r.request(ctx, plan)
			diags.Append(d...)
			if diags.HasError() {
				return nil, diags
			}
			body, err := built.toAPI()
			if err != nil {
				diags.AddError("failed to encode "+r.kind.typeName(), err.Error())
				return nil, diags
			}
			return []tfutil.ServerCall{{What: what, Send: func(ctx context.Context) error {
				_, err := r.client.API.ValidateNotificationChannelCreate(ctx,
					api.ValidateNotificationChannelCreateRequest{ProjectID: projectID}, *body)
				return err
			}}}, diags
		},
		Update: func(ctx context.Context, plan, state *M) ([]tfutil.ServerCall, diag.Diagnostics) {
			var diags diag.Diagnostics
			projectID, channelID := PM(state).channel().parseIDs(&diags)
			if diags.HasError() {
				return nil, diags
			}
			built, d := r.request(ctx, plan)
			diags.Append(d...)
			if diags.HasError() {
				return nil, diags
			}
			return []tfutil.ServerCall{{What: what, Send: func(ctx context.Context) error {
				body, err := r.updateRequest(ctx, projectID, channelID, plan, built)
				if err != nil {
					return err
				}
				_, err = r.client.API.ValidateNotificationChannelUpdate(ctx,
					api.ValidateNotificationChannelUpdateRequest{ProjectID: projectID, ChannelID: channelID}, *body)
				return err
			}}}, diags
		},
	})
}

func (r *channelResource[M, P, PM]) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan M
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	resp.Diagnostics.Append(r.create(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *channelResource[M, P, PM]) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state M
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	gone, diags := r.read(ctx, &state)
	resp.Diagnostics.Append(diags...)
	if gone {
		resp.State.RemoveResource(ctx)
		return
	}
	if resp.Diagnostics.HasError() {
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *channelResource[M, P, PM]) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan M
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	resp.Diagnostics.Append(r.update(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *channelResource[M, P, PM]) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state M
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	resp.Diagnostics.Append(r.delete(ctx, PM(&state).channel())...)
}

// ImportState accepts "<project_id>:<channel_id>".
func (r *channelResource[M, P, PM]) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	importChannel(ctx, req, resp)
}

// UpgradeState drops the routing attributes from a state that an earlier
// version stored (channelStateUpgraders).
func (r *channelResource[M, P, PM]) UpgradeState(context.Context) map[int64]resource.StateUpgrader {
	return channelStateUpgraders()
}

// create stores the planned channel and writes the server's answer into plan.
func (r *channelResource[M, P, PM]) create(ctx context.Context, plan *M) diag.Diagnostics {
	var diags diag.Diagnostics
	channel := PM(plan).channel()

	projectID := channel.parseProjectID(&diags)
	if diags.HasError() {
		return diags
	}
	built, d := r.request(ctx, plan)
	diags.Append(d...)
	if diags.HasError() {
		return diags
	}
	body, err := built.toAPI()
	if err != nil {
		diags.AddError("failed to encode "+r.kind.typeName(), err.Error())
		return diags
	}

	tflog.Info(ctx, "creating "+r.kind.typeName(), map[string]any{
		"project_id": channel.ProjectID.ValueString(),
		"name":       channel.Name.ValueString(),
	})

	out, err := r.client.API.CreateNotificationChannel(ctx, api.CreateNotificationChannelRequest{ProjectID: projectID}, *body)
	if err != nil {
		tfutil.AddAPIError(&diags, "create "+r.kind.typeName()+" failed", err)
		return diags
	}
	diags.Append(r.apply(ctx, &out.Channel, plan)...)
	return diags
}

// read writes the stored channel into state. It returns gone when the backend
// reports that the channel does not exist (404 or 403), and the caller then
// removes it from the state.
func (r *channelResource[M, P, PM]) read(ctx context.Context, state *M) (gone bool, diags diag.Diagnostics) {
	projectID, channelID := PM(state).channel().parseIDs(&diags)
	if diags.HasError() {
		return false, diags
	}
	out, err := r.client.API.GetNotificationChannel(ctx, api.GetNotificationChannelRequest{ProjectID: projectID, ChannelID: channelID})
	if err != nil {
		if client.IsNotFound(err) {
			return true, diags
		}
		tfutil.AddAPIError(&diags, "read "+r.kind.typeName()+" failed", err)
		return false, diags
	}
	diags.Append(r.apply(ctx, &out.Channel, state)...)
	return false, diags
}

// update stores the planned channel and writes the server's answer into plan.
func (r *channelResource[M, P, PM]) update(ctx context.Context, plan *M) diag.Diagnostics {
	var diags diag.Diagnostics
	channel := PM(plan).channel()

	projectID, channelID := channel.parseIDs(&diags)
	if diags.HasError() {
		return diags
	}
	built, d := r.request(ctx, plan)
	diags.Append(d...)
	if diags.HasError() {
		return diags
	}
	body, err := r.updateRequest(ctx, projectID, channelID, plan, built)
	if err != nil {
		tfutil.AddAPIError(&diags, "update "+r.kind.typeName()+" failed", err)
		return diags
	}

	tflog.Info(ctx, "updating "+r.kind.typeName(), map[string]any{"id": channel.ID.ValueString()})

	out, err := r.client.API.UpdateNotificationChannel(ctx, api.UpdateNotificationChannelRequest{ProjectID: projectID, ChannelID: channelID}, *body)
	if err != nil {
		tfutil.AddAPIError(&diags, "update "+r.kind.typeName()+" failed", err)
		return diags
	}
	diags.Append(r.apply(ctx, &out.Channel, plan)...)
	return diags
}

func (r *channelResource[M, P, PM]) delete(ctx context.Context, channel *channelModel) diag.Diagnostics {
	var diags diag.Diagnostics

	projectID, channelID := channel.parseIDs(&diags)
	if diags.HasError() {
		return diags
	}

	tflog.Info(ctx, "deleting "+r.kind.typeName(), map[string]any{"id": channel.ID.ValueString()})

	_, err := r.client.API.DeleteNotificationChannel(ctx, api.DeleteNotificationChannelRequest{ProjectID: projectID, ChannelID: channelID})
	if err != nil && !client.IsNotFound(err) {
		tfutil.AddAPIError(&diags, "delete "+r.kind.typeName()+" failed", err)
	}
	return diags
}

// request builds the body of a create, and of an update before updateRequest.
func (r *channelResource[M, P, PM]) request(ctx context.Context, plan *M) (channelRequest[P], diag.Diagnostics) {
	channel := PM(plan).channel()
	body := channelRequest[P]{Name: channel.Name.ValueString(), Type: r.kind.name}

	rateLimit, diags := buildRateLimit(ctx, channel.RateLimit)
	if diags.HasError() {
		return body, diags
	}
	body.RateLimit = rateLimit

	params, d := r.kind.toAPI(ctx, plan)
	diags.Append(d...)
	body.Params = params
	return body, diags
}

// updateRequest converts the body of an update. The server replaces the params
// with the body's, so when the type has settings that a plan can leave to the
// server it reads the channel first and sends those back as they are stored.
func (r *channelResource[M, P, PM]) updateRequest(
	ctx context.Context, projectID uint32, channelID uint64, plan *M, body channelRequest[P],
) (*api.NotificationChannelRequest, error) {
	if r.kind.keepUnstated != nil {
		out, err := r.client.API.GetNotificationChannel(ctx, api.GetNotificationChannelRequest{ProjectID: projectID, ChannelID: channelID})
		if err != nil {
			return nil, err
		}
		stored, err := channelFromAPI(&out.Channel)
		if err != nil {
			return nil, err
		}
		var held P
		if err := json.Unmarshal(stored.Params, &held); err != nil {
			return nil, fmt.Errorf("decoding the stored %s params: %w", r.kind.name, err)
		}
		r.kind.keepUnstated(&held, plan, &body.Params)
	}
	return body.toAPI()
}

// apply writes a channel that the server answered with into m.
func (r *channelResource[M, P, PM]) apply(ctx context.Context, served *api.NotificationChannel, m *M) diag.Diagnostics {
	var diags diag.Diagnostics
	ch, err := channelFromAPI(served)
	if err != nil {
		diags.AddError("failed to decode "+r.kind.typeName(), err.Error())
		return diags
	}
	rejectChannelType(r.kind.name, ch, &diags)
	if diags.HasError() {
		return diags
	}

	// The params go first: fromAPI reads the prior shared attributes.
	var params P
	if err := json.Unmarshal(ch.Params, &params); err != nil {
		diags.AddWarning("failed to decode "+r.kind.name+" params", err.Error())
	} else {
		diags.Append(r.kind.fromAPI(&params, m)...)
	}
	diags.Append(applyShared(ctx, ch, PM(m).channel())...)
	return diags
}

// channelRequest is a channel create or update body: the fields every type
// shares, the type, and that type's generated params, so the body names only
// keys the spec lists.
type channelRequest[P any] struct {
	Name      string                            `json:"name"`
	RateLimit *api.NotificationChannelRateLimit `json:"rateLimit,omitzero"`
	Type      string                            `json:"type"`
	Params    P                                 `json:"params"`
}

// toAPI converts the body to the generated union through its JSON form, so
// one builder serves every transport.
func (r channelRequest[P]) toAPI() (*api.NotificationChannelRequest, error) {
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

// channelResponse is a channel as the server returns it: the shared fields,
// the type, and the type's params left raw for the resource to decode.
type channelResponse struct {
	api.BaseNotificationChannel
	Type   string          `json:"type"`
	Params json.RawMessage `json:"params"`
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

// parseProjectID returns the project ID, or adds a diagnostic.
func (m *channelModel) parseProjectID(diags *diag.Diagnostics) uint32 {
	id, err := strconv.ParseUint(m.ProjectID.ValueString(), 10, 32)
	if err != nil {
		diags.AddError("invalid project_id", err.Error())
	}
	return uint32(id)
}

// parseIDs returns the IDs of a stored channel, or adds a diagnostic for the
// first that does not parse.
func (m *channelModel) parseIDs(diags *diag.Diagnostics) (projectID uint32, channelID uint64) {
	projectID = m.parseProjectID(diags)
	if diags.HasError() {
		return 0, 0
	}
	channelID, err := strconv.ParseUint(m.ID.ValueString(), 10, 64)
	if err != nil {
		diags.AddError("invalid channel ID", err.Error())
	}
	return projectID, channelID
}
