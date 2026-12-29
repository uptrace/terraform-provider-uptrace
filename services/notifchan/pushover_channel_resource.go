package notifchan

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework-validators/int64validator"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/uptrace/terraform/api"
	"github.com/uptrace/terraform/tfutil"
)

type pushoverChannelModel struct {
	channelModel

	Token    types.String `tfsdk:"token"`
	UserKey  types.String `tfsdk:"user_key"`
	Priority types.Int64  `tfsdk:"priority"`
	Sound    types.String `tfsdk:"sound"`
}

var pushoverKind = kind[pushoverChannelModel, api.PushoverParams]{
	name:        "pushover",
	description: "Manages an Uptrace Pushover notification channel.",
	attributes:  pushoverAttributes,
	toAPI:       pushoverToAPI,
	fromAPI:     pushoverFromAPI,
}

func pushoverAttributes() map[string]schema.Attribute {
	return map[string]schema.Attribute{
		"token": schema.StringAttribute{
			Required:    true,
			Sensitive:   true,
			Description: "Pushover application token.",
		},
		"user_key": schema.StringAttribute{
			Required:    true,
			Sensitive:   true,
			Description: "Pushover user key.",
		},
		"priority": schema.Int64Attribute{
			Optional:    true,
			Description: "Priority from -2 (lowest) to 2 (emergency).",
			Validators: []validator.Int64{
				int64validator.Between(-2, 2),
			},
		},
		"sound": schema.StringAttribute{
			Optional:    true,
			Description: "Notification sound.",
		},
	}
}

func pushoverToAPI(_ context.Context, m *pushoverChannelModel) (api.PushoverParams, diag.Diagnostics) {
	// The server requires priority and sound; an unset one goes as its zero value,
	// which Pushover reads as normal priority and the user's default sound.
	//exhaustruct:enforce
	return api.PushoverParams{
		Token:    m.Token.ValueString(),
		UserKey:  m.UserKey.ValueString(),
		Priority: int(m.Priority.ValueInt64()),
		Sound:    m.Sound.ValueString(),
	}, nil
}

func pushoverFromAPI(p *api.PushoverParams, m *pushoverChannelModel) diag.Diagnostics {
	m.Token = tfutil.PreserveIfEmpty(p.Token, m.Token)
	m.UserKey = tfutil.PreserveIfEmpty(p.UserKey, m.UserKey)
	if p.Priority != 0 || !m.Priority.IsNull() {
		m.Priority = types.Int64Value(int64(p.Priority))
	}
	if p.Sound != "" {
		m.Sound = types.StringValue(p.Sound)
	} else {
		m.Sound = types.StringNull()
	}
	return nil
}
