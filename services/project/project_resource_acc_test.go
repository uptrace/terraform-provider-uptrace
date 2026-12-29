package project_test

import (
	"context"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"

	"github.com/uptrace/terraform/api"
	"github.com/uptrace/terraform/client"
	"github.com/uptrace/terraform/testutil"
)

func testAccProjectConfig(orgName, projectName string) string {
	return fmt.Sprintf(`
resource "uptrace_org" "test" {
  name = %q
}

resource "uptrace_project" "test" {
  org_id = uptrace_org.test.id
  name   = %q
}
`, orgName, projectName)
}

func testAccProjectConfigWithRetention(orgName, projectName, spanRetention, spanTimeRange string) string {
	return fmt.Sprintf(`
resource "uptrace_org" "test" {
  name = %q
}

resource "uptrace_project" "test" {
  org_id          = uptrace_org.test.id
  name            = %q
  span_retention  = %q
  span_time_range = %q
}
`, orgName, projectName, spanRetention, spanTimeRange)
}

func testAccCheckProjectDestroy(t *testing.T) resource.TestCheckFunc {
	return func(s *terraform.State) error {
		c := testutil.TestAccClient(t)
		for _, rs := range s.RootModule().Resources {
			if rs.Type != "uptrace_project" {
				continue
			}
			projectID, err := strconv.ParseUint(rs.Primary.ID, 10, 32)
			if err != nil {
				return fmt.Errorf("invalid project ID %q: %w", rs.Primary.ID, err)
			}
			err = testutil.CheckGone(context.Background(), "project "+rs.Primary.ID, func(ctx context.Context) error {
				_, err := c.API.GetProject(ctx, api.GetProjectRequest{ProjectID: uint32(projectID)})
				return err
			})
			if err != nil {
				return err
			}
		}
		return nil
	}
}

func TestAccProject_basic(t *testing.T) {
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testutil.PreCheck(t) },
		ProtoV6ProviderFactories: testutil.ProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckProjectDestroy(t),
		Steps: []resource.TestStep{
			{
				Config: testAccProjectConfig("acc-test-project-org", "acc-test-project"),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttrSet("uptrace_project.test", "id"),
					resource.TestCheckResourceAttrSet("uptrace_project.test", "org_id"),
					resource.TestCheckResourceAttr("uptrace_project.test", "name", "acc-test-project"),
				),
			},
			{
				Config: testAccProjectConfig("acc-test-project-org", "acc-test-project-renamed"),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("uptrace_project.test", "name", "acc-test-project-renamed"),
				),
			},
			{
				ResourceName:      "uptrace_project.test",
				ImportState:       true,
				ImportStateVerify: true,
				ImportStateIdFunc: func(s *terraform.State) (string, error) {
					rs, ok := s.RootModule().Resources["uptrace_project.test"]
					if !ok {
						return "", fmt.Errorf("uptrace_project.test not found in state")
					}
					return fmt.Sprintf("%s:%s", rs.Primary.Attributes["org_id"], rs.Primary.ID), nil
				},
			},
		},
	})
}

func TestAccProject_retentionRoundTrip(t *testing.T) {
	const (
		spanRetention = "672h" // server minimum
		spanTimeRange = "6h"
		bumped        = "1000h"
	)
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testutil.PreCheck(t) },
		ProtoV6ProviderFactories: testutil.ProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckProjectDestroy(t),
		Steps: []resource.TestStep{
			{
				Config: testAccProjectConfigWithRetention("acc-retention-org", "acc-retention-project", spanRetention, spanTimeRange),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("uptrace_project.test", "span_retention", spanRetention),
					resource.TestCheckResourceAttr("uptrace_project.test", "span_time_range", spanTimeRange),
				),
			},
			{
				// No change — should be a clean no-op plan despite CE's
				// Read-side retention override.
				Config:   testAccProjectConfigWithRetention("acc-retention-org", "acc-retention-project", spanRetention, spanTimeRange),
				PlanOnly: true,
			},
			{
				// User bumps retention — should apply cleanly.
				Config: testAccProjectConfigWithRetention("acc-retention-org", "acc-retention-project", bumped, spanTimeRange),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("uptrace_project.test", "span_retention", bumped),
				),
			},
		},
	})
}

func TestAccProject_disappearsOutOfBand(t *testing.T) {
	config := testAccProjectConfig("acc-disappear-project-org", "acc-disappear-project")
	var projectID string

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testutil.PreCheck(t) },
		ProtoV6ProviderFactories: testutil.ProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckProjectDestroy(t),
		Steps: []resource.TestStep{
			{
				Config: config,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttrSet("uptrace_project.test", "id"),
					captureProjectID("uptrace_project.test", &projectID),
				),
			},
			{
				PreConfig: func() {
					deleteProjectOutOfBand(t, projectID)
				},
				Config: config,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttrSet("uptrace_project.test", "id"),
					resource.TestCheckResourceAttr("uptrace_project.test", "name", "acc-disappear-project"),
				),
			},
		},
	})
}

func captureProjectID(resourceAddr string, dest *string) resource.TestCheckFunc {
	return func(s *terraform.State) error {
		rs, ok := s.RootModule().Resources[resourceAddr]
		if !ok {
			return fmt.Errorf("resource %s not found", resourceAddr)
		}
		*dest = rs.Primary.ID
		return nil
	}
}

func deleteProjectOutOfBand(t *testing.T, projectID string) {
	t.Helper()
	if projectID == "" {
		t.Fatal("project ID was not captured before out-of-band delete")
	}

	id, err := strconv.ParseUint(projectID, 10, 32)
	if err != nil {
		t.Fatalf("invalid project ID %q: %v", projectID, err)
	}

	c := testutil.TestAccClient(t)
	_, err = c.API.DeleteProject(context.Background(), api.DeleteProjectRequest{ProjectID: uint32(id)})
	if err != nil && !client.IsNotFound(err) {
		t.Fatalf("delete project %d out-of-band: %v", id, err)
	}
	// The server drops its cached project on the delete's PostgreSQL
	// notification, after the delete answers: until then a read returns the
	// deleted project, and the next step's refresh would find nothing to
	// recreate.
	err = testutil.CheckGone(context.Background(), "project "+projectID, func(ctx context.Context) error {
		_, err := c.API.GetProject(ctx, api.GetProjectRequest{ProjectID: uint32(id)})
		return err
	})
	if err != nil {
		t.Fatalf("project %d deleted out-of-band: %v", id, err)
	}
}

// TestAccProject_refusedAtPlan pins the plan-time check against the server's
// validate routes: the server refuses a span retention below its minimum, which
// the provider's duration check lets through, and the plan of the update fails
// before any apply.
func TestAccProject_refusedAtPlan(t *testing.T) {
	const orgName = "acc-project-refused-org"
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testutil.PreCheck(t) },
		ProtoV6ProviderFactories: testutil.ProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckProjectDestroy(t),
		Steps: []resource.TestStep{
			{Config: testAccProjectConfig(orgName, "acc-project-refused")},
			{
				Config:      testAccProjectConfigWithRetention(orgName, "acc-project-refused", "1s", "6h"),
				PlanOnly:    true,
				ExpectError: regexp.MustCompile(`refuses this project`),
			},
			{Config: testAccProjectConfig(orgName, "acc-project-refused"), PlanOnly: true},
		},
	})
}

// TestAccProject_timeRangeRefusedAtPlan pins the plan-time check of the time
// ranges, which the apply writes with a patch after the update: the server
// refuses a span time range under a minute, which the provider's duration
// check lets through, and the plan fails before any apply.
func TestAccProject_timeRangeRefusedAtPlan(t *testing.T) {
	const orgName = "acc-project-time-range-org"
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testutil.PreCheck(t) },
		ProtoV6ProviderFactories: testutil.ProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckProjectDestroy(t),
		Steps: []resource.TestStep{
			{Config: testAccProjectConfig(orgName, "acc-project-time-range")},
			{
				Config:      testAccProjectConfigWithRetention(orgName, "acc-project-time-range", "672h", "1s"),
				PlanOnly:    true,
				ExpectError: regexp.MustCompile(`refuses this project`),
			},
			{Config: testAccProjectConfig(orgName, "acc-project-time-range"), PlanOnly: true},
		},
	})
}

// TestAccProject_keepsSettingsMadeOutsideTerraform turns on three settings through the API, as the
// UI does, that the configuration does not state. A rename keeps them, and the plan after it is
// empty. A configuration that states them owns them, their off values included. It verifies
// terraform:QS-4.
func TestAccProject_keepsSettingsMadeOutsideTerraform(t *testing.T) {
	const orgName = "acc-project-keep-org"
	var projectID string
	withSettings := func(settings string) string {
		return fmt.Sprintf(`
resource "uptrace_org" "test" {
  name = %q
}

resource "uptrace_project" "test" {
  org_id = uptrace_org.test.id
  name   = "acc-project-keep-renamed"
  %s
}
`, orgName, settings)
	}
	stored := func(skip bool, labels ...string) resource.TestCheckFunc {
		return func(*terraform.State) error {
			project := getProject(t, projectID)
			if project.SkipMessageAttrs != skip || project.SkipMonitorFailingEmails != skip ||
				!slices.Equal(project.HaReplicaLabels, labels) {
				return fmt.Errorf("the server holds skipMessageAttrs=%t skipMonitorFailingEmails=%t haReplicaLabels=%q, want %t %t %q",
					project.SkipMessageAttrs, project.SkipMonitorFailingEmails, project.HaReplicaLabels, skip, skip, labels)
			}
			return nil
		}
	}

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testutil.PreCheck(t) },
		ProtoV6ProviderFactories: testutil.ProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckProjectDestroy(t),
		Steps: []resource.TestStep{
			{
				Config: testAccProjectConfig(orgName, "acc-project-keep"),
				Check: resource.ComposeAggregateTestCheckFunc(
					captureProjectID("uptrace_project.test", &projectID),
					resource.TestCheckResourceAttr("uptrace_project.test", "skip_message_attrs", "false"),
					resource.TestCheckResourceAttr("uptrace_project.test", "ha_replica_labels.#", "0"),
				),
			},
			{
				PreConfig: func() {
					skip := true
					id := parseProjectID(t, projectID)
					_, err := testutil.TestAccClient(t).API.UpdateProject(context.Background(),
						api.UpdateProjectRequest{ProjectID: id},
						api.ProjectUpdateRequest{ProjectCreateRequest: api.ProjectCreateRequest{
							Name:                     "acc-project-keep",
							SkipMessageAttrs:         &skip,
							SkipMonitorFailingEmails: &skip,
							HaReplicaLabels:          &[]string{"replica", "cluster"},
						}})
					if err != nil {
						t.Fatalf("setting the project settings through the API: %v", err)
					}
				},
				Config: testAccProjectConfig(orgName, "acc-project-keep-renamed"),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("uptrace_project.test", "name", "acc-project-keep-renamed"),
					resource.TestCheckResourceAttr("uptrace_project.test", "skip_message_attrs", "true"),
					resource.TestCheckResourceAttr("uptrace_project.test", "skip_monitor_failing_emails", "true"),
					resource.TestCheckResourceAttr("uptrace_project.test", "ha_replica_labels.0", "replica"),
					resource.TestCheckResourceAttr("uptrace_project.test", "ha_replica_labels.1", "cluster"),
					stored(true, "replica", "cluster"),
				),
			},
			{Config: testAccProjectConfig(orgName, "acc-project-keep-renamed"), PlanOnly: true},
			{
				Config: withSettings(`ha_replica_labels = ["pod"]`),
				Check:  stored(true, "pod"),
			},
			{
				Config: withSettings("skip_message_attrs = false\n  skip_monitor_failing_emails = false\n  ha_replica_labels = []"),
				Check:  stored(false),
			},
			{
				ResourceName:      "uptrace_project.test",
				ImportState:       true,
				ImportStateVerify: true,
				ImportStateIdFunc: func(s *terraform.State) (string, error) {
					rs, ok := s.RootModule().Resources["uptrace_project.test"]
					if !ok {
						return "", fmt.Errorf("uptrace_project.test not found in state")
					}
					return fmt.Sprintf("%s:%s", rs.Primary.Attributes["org_id"], rs.Primary.ID), nil
				},
			},
		},
	})
}

// beforeApply runs a function between the plan and the apply of a step.
type beforeApply func() error

func (f beforeApply) CheckPlan(_ context.Context, _ plancheck.CheckPlanRequest, resp *plancheck.CheckPlanResponse) {
	resp.Error = f()
}

// TestAccProject_failingSwitchTurnedOnAfterThePlan turns the switch on through the API between the
// plan and the apply of a rename. The apply succeeds. It leaves the switch on when the configuration
// does not state it, and turns it off when the configuration states false. It verifies
// terraform:QS-1.
func TestAccProject_failingSwitchTurnedOnAfterThePlan(t *testing.T) {
	const orgName = "acc-project-switch-org"
	var projectID string
	config := func(name, settings string) string {
		return fmt.Sprintf(`
resource "uptrace_org" "test" {
  name = %q
}

resource "uptrace_project" "test" {
  org_id = uptrace_org.test.id
  name   = %q
  %s
}
`, orgName, name, settings)
	}
	setSwitch := func(name string, skip bool) error {
		_, err := testutil.TestAccClient(t).API.UpdateProject(context.Background(),
			api.UpdateProjectRequest{ProjectID: parseProjectID(t, projectID)},
			api.ProjectUpdateRequest{ProjectCreateRequest: api.ProjectCreateRequest{
				Name: name, SkipMonitorFailingEmails: &skip,
			}})
		return err
	}
	turnedOnAfterPlan := func(name string) resource.ConfigPlanChecks {
		return resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
			beforeApply(func() error { return setSwitch(name, true) }),
		}}
	}
	stored := func(want bool) resource.TestCheckFunc {
		return func(*terraform.State) error {
			if got := getProject(t, projectID).SkipMonitorFailingEmails; got != want {
				return fmt.Errorf("the server holds skipMonitorFailingEmails=%t, want %t", got, want)
			}
			return nil
		}
	}

	const explicitOff = "skip_monitor_failing_emails = false"
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testutil.PreCheck(t) },
		ProtoV6ProviderFactories: testutil.ProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckProjectDestroy(t),
		Steps: []resource.TestStep{
			{
				Config: config("acc-project-switch", ""),
				Check:  captureProjectID("uptrace_project.test", &projectID),
			},
			{
				Config:           config("acc-project-switch-unset", ""),
				ConfigPlanChecks: turnedOnAfterPlan("acc-project-switch"),
				Check:            stored(true),
			},
			{
				// The refresh takes the value that the apply left to the server.
				Config: config("acc-project-switch-unset", ""),
				Check:  resource.TestCheckResourceAttr("uptrace_project.test", "skip_monitor_failing_emails", "true"),
			},
			{
				Config: config("acc-project-switch-unset", explicitOff),
				Check:  stored(false),
			},
			{
				Config:           config("acc-project-switch-off", explicitOff),
				ConfigPlanChecks: turnedOnAfterPlan("acc-project-switch-unset"),
				Check:            stored(false),
			},
			{
				ResourceName:      "uptrace_project.test",
				ImportState:       true,
				ImportStateVerify: true,
				ImportStateIdFunc: func(s *terraform.State) (string, error) {
					rs, ok := s.RootModule().Resources["uptrace_project.test"]
					if !ok {
						return "", fmt.Errorf("uptrace_project.test not found in state")
					}
					return fmt.Sprintf("%s:%s", rs.Primary.Attributes["org_id"], rs.Primary.ID), nil
				},
			},
		},
	})
}

func parseProjectID(t *testing.T, projectID string) uint32 {
	t.Helper()
	id, err := strconv.ParseUint(projectID, 10, 32)
	if err != nil {
		t.Fatalf("invalid project ID %q: %v", projectID, err)
	}
	return uint32(id)
}

func getProject(t *testing.T, projectID string) api.Project {
	t.Helper()
	out, err := testutil.TestAccClient(t).API.GetProject(context.Background(),
		api.GetProjectRequest{ProjectID: parseProjectID(t, projectID)})
	if err != nil {
		t.Fatalf("reading project %s: %v", projectID, err)
	}
	return out.Project
}
