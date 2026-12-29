package notifchan

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/uptrace/terraform/api"
)

type telegramChannelModel struct {
	channelModel

	ChatID types.Int64 `tfsdk:"chat_id"`
}

var telegramKind = kind[telegramChannelModel, api.TelegramParams]{
	name:        "telegram",
	description: "Manages an Uptrace Telegram notification channel.",
	attributes:  telegramAttributes,
	toAPI:       telegramToAPI,
	fromAPI:     telegramFromAPI,
}

func telegramAttributes() map[string]schema.Attribute {
	return map[string]schema.Attribute{
		"chat_id": schema.Int64Attribute{
			Required:    true,
			Description: "Telegram chat ID.",
		},
	}
}

func telegramToAPI(_ context.Context, m *telegramChannelModel) (api.TelegramParams, diag.Diagnostics) {
	//exhaustruct:enforce
	return api.TelegramParams{
		ChatID: m.ChatID.ValueInt64(),
	}, nil
}

func telegramFromAPI(p *api.TelegramParams, m *telegramChannelModel) diag.Diagnostics {
	m.ChatID = types.Int64Value(p.ChatID)
	return nil
}
