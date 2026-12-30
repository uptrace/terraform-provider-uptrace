package routingrule_test

import (
	"context"
	"fmt"
	"regexp"
	"strconv"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"

	"github.com/uptrace/terraform/api"
	"github.com/uptrace/terraform/testutil"
)

// testAccRoutingRuleBase is a project with an error monitor and a webhook
// channel for a routing rule to name.
func testAccRoutingRuleBase(orgName, projectName string) string {
	return fmt.Sprintf(`
resource "uptrace_org" "test" {
  name = %q
}

resource "uptrace_project" "test" {
  org_id = uptrace_org.test.id
  name   = %q
}

resource "uptrace_error_monitor" "test" {
  project_id = uptrace_project.test.id
  name       = "acc routing rule errors"

  params = {
    metrics = [{ name = "uptrace_tracing_logs", alias = "$logs" }]
    query   = "sum($logs) | where _system in (\"log:error\", \"log:fatal\")"
  }
}

resource "uptrace_webhook_channel" "test" {
  project_id = uptrace_project.test.id
  name       = "acc-routing-rule-webhook"
  url        = "https://example.com/alerts"
}
`, orgName, projectName)
}

func testAccCheckRoutingRuleDestroy(t *testing.T) resource.TestCheckFunc {
	return func(s *terraform.State) error {
		c := testutil.TestAccClient(t)
		for _, rs := range s.RootModule().Resources {
			if rs.Type != "uptrace_routing_rule" {
				continue
			}
			ruleID, err := strconv.ParseUint(rs.Primary.ID, 10, 64)
			if err != nil {
				return fmt.Errorf("invalid routing rule ID %q: %w", rs.Primary.ID, err)
			}
			projectID, err := strconv.ParseUint(rs.Primary.Attributes["project_id"], 10, 32)
			if err != nil {
				return fmt.Errorf("invalid project ID %q: %w", rs.Primary.Attributes["project_id"], err)
			}
			err = testutil.CheckGone(context.Background(), "routing rule "+rs.Primary.ID, func(ctx context.Context) error {
				_, err := c.API.GetRoutingRule(ctx, api.GetRoutingRuleRequest{ProjectID: uint32(projectID), RoutingRuleID: ruleID})
				return err
			})
			if err != nil {
				return err
			}
		}
		return nil
	}
}

func TestAccRoutingRule_basic(t *testing.T) {
	const addr = "uptrace_routing_rule.test"
	base := testAccRoutingRuleBase("acc-routing-rule-org", "acc-routing-rule-project")
	scoped := base + `
resource "uptrace_routing_rule" "test" {
  project_id  = uptrace_project.test.id
  name        = "acc high errors"
  monitor_ids = [uptrace_error_monitor.test.id]

  matchers = [
    { key = "alert.priority", op = "=", value = ["high", "medium"] },
    { key = "service_name", op = "~", value = ["^api-"] },
  ]

  channel_ids = [uptrace_webhook_channel.test.id]
}
`
	everything := base + `
resource "uptrace_routing_rule" "test" {
  project_id   = uptrace_project.test.id
  name         = "acc every tagged monitor"
  all_monitors = true
  expression   = "\"team:backend\" in monitorTags()"

  channel_ids = [uptrace_webhook_channel.test.id]
}
`
	incidents := base + `
resource "uptrace_routing_rule" "test" {
  project_id   = uptrace_project.test.id
  name         = "acc high incidents"
  subject      = "incident"
  all_monitors = true

  matchers = [
    { key = "incident.priority", op = "=", value = ["high"] },
  ]

  channel_ids = [uptrace_webhook_channel.test.id]
}
`
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testutil.PreCheck(t) },
		ProtoV6ProviderFactories: testutil.ProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckRoutingRuleDestroy(t),
		Steps: []resource.TestStep{
			{
				Config: scoped,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttrSet(addr, "id"),
					resource.TestCheckResourceAttr(addr, "subject", "alert"),
					resource.TestCheckResourceAttr(addr, "all_monitors", "false"),
					resource.TestCheckResourceAttr(addr, "monitor_ids.#", "1"),
					resource.TestCheckTypeSetElemAttrPair(addr, "monitor_ids.*", "uptrace_error_monitor.test", "id"),
					resource.TestCheckResourceAttr(addr, "matchers.#", "2"),
					resource.TestCheckResourceAttr(addr, "matchers.0.value.1", "medium"),
					resource.TestCheckResourceAttr(addr, "matchers.1.op", "~"),
					resource.TestCheckResourceAttr(addr, "channel_ids.#", "1"),
					resource.TestCheckTypeSetElemAttrPair(addr, "channel_ids.*", "uptrace_webhook_channel.test", "id"),
					resource.TestCheckNoResourceAttr(addr, "expression"),
				),
			},
			{Config: scoped, PlanOnly: true},
			{
				// From one monitor to every monitor, with an expression in
				// place of the matchers.
				Config: everything,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(addr, "name", "acc every tagged monitor"),
					resource.TestCheckResourceAttr(addr, "all_monitors", "true"),
					resource.TestCheckResourceAttr(addr, "monitor_ids.#", "0"),
					resource.TestCheckResourceAttr(addr, "matchers.#", "0"),
					resource.TestCheckResourceAttr(addr, "expression", `"team:backend" in monitorTags()`),
				),
			},
			{Config: everything, PlanOnly: true},
			{
				Config: incidents,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(addr, "subject", "incident"),
					resource.TestCheckResourceAttr(addr, "matchers.0.key", "incident.priority"),
					resource.TestCheckNoResourceAttr(addr, "expression"),
				),
			},
			{Config: incidents, PlanOnly: true},
			{
				ResourceName:      addr,
				ImportState:       true,
				ImportStateVerify: true,
				ImportStateIdFunc: func(s *terraform.State) (string, error) {
					rs, ok := s.RootModule().Resources[addr]
					if !ok {
						return "", fmt.Errorf("%s not found in state", addr)
					}
					return fmt.Sprintf("%s:%s", rs.Primary.Attributes["project_id"], rs.Primary.ID), nil
				},
			},
		},
	})
}

// TestAccRoutingRule_refusedAtPlan pins the plan-time check against the
// server's validate routes: a channel the project does not hold is a rule
// only the server can check, and it fails the plan, so no apply starts.
func TestAccRoutingRule_refusedAtPlan(t *testing.T) {
	base := testAccRoutingRuleBase("acc-routing-rule-refused-org", "acc-routing-rule-refused-project")
	refused := base + `
resource "uptrace_routing_rule" "test" {
  project_id   = uptrace_project.test.id
  name         = "acc refused"
  all_monitors = true

  channel_ids = ["999999999"]
}
`
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testutil.PreCheck(t) },
		ProtoV6ProviderFactories: testutil.ProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckRoutingRuleDestroy(t),
		Steps: []resource.TestStep{
			{Config: base},
			{Config: refused, PlanOnly: true, ExpectError: regexp.MustCompile(`refuses this routing rule`)},
			{Config: base, PlanOnly: true},
		},
	})
}
