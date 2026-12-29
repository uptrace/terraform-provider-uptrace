package notifchan

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/setdefault"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/uptrace/terraform/api"
	"github.com/uptrace/terraform/tfutil"
)

type emailChannelModel struct {
	channelModel

	Everyone types.Bool `tfsdk:"everyone"`
	TeamIDs  types.Set  `tfsdk:"team_ids"`
	UserIDs  types.Set  `tfsdk:"user_ids"`
}

var emailKind = kind[emailChannelModel, api.EmailParams]{
	name:        "email",
	description: "Manages an Uptrace email notification channel. It addresses project members, not addresses: everyone, or the listed teams and users. Only members of the channel's project receive the email.",
	attributes:  emailAttributes,
	toAPI:       emailToAPI,
	fromAPI:     emailFromAPI,
	validate:    validateEmailAudience,
}

func emailAttributes() map[string]schema.Attribute {
	emptyIDs := types.SetValueMust(types.StringType, []attr.Value{})

	return map[string]schema.Attribute{
		"everyone": schema.BoolAttribute{
			Optional:    true,
			Computed:    true,
			Default:     booldefault.StaticBool(false),
			Description: "Email every member of the project, resolved on each delivery, so a later member is included. Conflicts with team_ids and user_ids.",
		},
		// team_ids and user_ids default to an empty set rather than null: the server
		// returns both lists as [] when everyone is set, and a null default would
		// then differ from the state on every read.
		"team_ids": schema.SetAttribute{
			Optional:    true,
			Computed:    true,
			ElementType: types.StringType,
			Default:     setdefault.StaticValue(emptyIDs),
			Description: "IDs of the teams whose members get the email. Set everyone, or at least one of team_ids and user_ids.",
		},
		"user_ids": schema.SetAttribute{
			Optional:    true,
			Computed:    true,
			ElementType: types.StringType,
			Default:     setdefault.StaticValue(emptyIDs),
			Description: "IDs of the users who get the email. Set everyone, or at least one of team_ids and user_ids.",
		},
	}
}

// validateEmailAudience holds the server's audience rule at plan time. The
// server clears both lists when everyone is set, so a config with both would
// show a diff on every plan; with neither, the server refuses the channel.
// Unknown values pass: the rule is checked again on apply.
func validateEmailAudience(cfg *emailChannelModel, diags *diag.Diagnostics) {
	if cfg.Everyone.IsUnknown() || cfg.TeamIDs.IsUnknown() || cfg.UserIDs.IsUnknown() {
		return
	}
	hasLists := len(cfg.TeamIDs.Elements()) > 0 || len(cfg.UserIDs.Elements()) > 0
	switch {
	case cfg.Everyone.ValueBool() && hasLists:
		diags.AddAttributeError(
			path.Root("everyone"),
			"everyone conflicts with team_ids and user_ids",
			"everyone addresses every project member, and the server drops team_ids and user_ids beside it. Set everyone, or list teams and users.",
		)
	case !cfg.Everyone.ValueBool() && !hasLists:
		diags.AddAttributeError(
			path.Root("everyone"),
			"the channel addresses no one",
			"Set everyone = true, or at least one of team_ids and user_ids.",
		)
	}
}

func emailToAPI(ctx context.Context, m *emailChannelModel) (api.EmailParams, diag.Diagnostics) {
	var diags diag.Diagnostics

	// The spec requires both lists, so an empty one goes as [], never null.
	teamIDs, d := tfutil.Uint64sFromSet(ctx, path.Root("team_ids"), m.TeamIDs)
	diags.Append(d...)
	userIDs, d := tfutil.Uint64sFromSet(ctx, path.Root("user_ids"), m.UserIDs)
	diags.Append(d...)
	if diags.HasError() {
		return api.EmailParams{}, diags
	}
	//exhaustruct:enforce
	return api.EmailParams{
		Everyone: m.Everyone.ValueBool(),
		TeamIDs:  teamIDs,
		UserIDs:  userIDs,
	}, diags
}

func emailFromAPI(p *api.EmailParams, m *emailChannelModel) diag.Diagnostics {
	var diags diag.Diagnostics
	m.Everyone = types.BoolValue(p.Everyone)
	teamIDs, d := tfutil.SetFromUint64s(p.TeamIDs)
	diags.Append(d...)
	userIDs, d := tfutil.SetFromUint64s(p.UserIDs)
	diags.Append(d...)
	m.TeamIDs = teamIDs
	m.UserIDs = userIDs

	return diags
}
