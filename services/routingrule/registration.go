package routingrule

import (
	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/resource"
)

// Registration declares the resources and data sources exposed by the routing rule service.
type Registration struct{}

func (Registration) Name() string {
	return "routingrule"
}

func (Registration) Resources() []func() resource.Resource {
	return []func() resource.Resource{
		NewRoutingRuleResource,
	}
}

func (Registration) DataSources() []func() datasource.DataSource {
	return nil
}
