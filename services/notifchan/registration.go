package notifchan

import (
	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/resource"
)

// Registration declares the resources and data sources exposed by the notification channel service.
type Registration struct{}

func (Registration) Name() string {
	return "notificationchannel"
}

func (Registration) Resources() []func() resource.Resource {
	return []func() resource.Resource{
		newResource(&alertmanagerKind),
		newResource(&emailKind),
		newResource(&googleChatKind),
		newResource(&incidentioKind),
		newResource(&mattermostKind),
		newResource(&opsgenieKind),
		newResource(&pagerdutyKind),
		newResource(&pushoverKind),
		newResource(&servicenowKind),
		newResource(&slackKind),
		newResource(&teamsKind),
		newResource(&telegramKind),
		newResource(&webhookKind),
	}
}

func (Registration) DataSources() []func() datasource.DataSource {
	return nil
}
