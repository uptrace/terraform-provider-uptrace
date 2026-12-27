package notifchan_test

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"regexp"
	"strconv"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"

	"github.com/uptrace/terraform/api"
	"github.com/uptrace/terraform/testutil"
)

func testAccWebhookChannelConfig(orgName, projectName, channelName, webhookURL string) string {
	return fmt.Sprintf(`
resource "uptrace_org" "test" {
  name = %q
}

resource "uptrace_project" "test" {
  org_id = uptrace_org.test.id
  name   = %q
}

resource "uptrace_webhook_channel" "test" {
  project_id = uptrace_project.test.id
  name       = %q
  url        = %q
}
`, orgName, projectName, channelName, webhookURL)
}

func TestAccWebhookChannel_basic(t *testing.T) {
	const (
		orgName     = "acc-webhook-channel-org"
		projectName = "acc-webhook-channel-project"
		webhookURL  = "https://example.com/alerts"
	)
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testutil.PreCheck(t) },
		ProtoV6ProviderFactories: testutil.ProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckChannelDestroy(t, "uptrace_webhook_channel"),
		Steps: []resource.TestStep{
			{
				Config: testAccWebhookChannelConfig(orgName, projectName, "acc-webhook-basic", webhookURL),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttrSet("uptrace_webhook_channel.test", "id"),
					resource.TestCheckResourceAttrSet("uptrace_webhook_channel.test", "project_id"),
					resource.TestCheckResourceAttr("uptrace_webhook_channel.test", "name", "acc-webhook-basic"),
					resource.TestCheckResourceAttr("uptrace_webhook_channel.test", "url", webhookURL),
					resource.TestCheckResourceAttrSet("uptrace_webhook_channel.test", "status"),
				),
			},
			{
				Config:   testAccWebhookChannelConfig(orgName, projectName, "acc-webhook-basic", webhookURL),
				PlanOnly: true,
			},
			{
				Config: testAccWebhookChannelConfig(orgName, projectName, "acc-webhook-basic-renamed", webhookURL),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("uptrace_webhook_channel.test", "name", "acc-webhook-basic-renamed"),
				),
			},
			{
				ResourceName:      "uptrace_webhook_channel.test",
				ImportState:       true,
				ImportStateVerify: true,
				// URL is Sensitive and the backend redacts it on read, so it can't
				// round-trip through import verification.
				ImportStateVerifyIgnore: []string{"url"},
				ImportStateIdFunc:       importStateIDFunc("uptrace_webhook_channel.test"),
			},
		},
	})
}

func testAccWebhookChannelConfigWithPayload(orgName, projectName, channelName, webhookURL string) string {
	return fmt.Sprintf(`
resource "uptrace_org" "test" {
  name = %q
}

resource "uptrace_project" "test" {
  org_id = uptrace_org.test.id
  name   = %q
}

resource "uptrace_webhook_channel" "test" {
  project_id = uptrace_project.test.id
  name       = %q
  url        = %q

  payload = jsonencode({
    source   = "uptrace"
    severity = "high"
  })
}
`, orgName, projectName, channelName, webhookURL)
}

func TestAccWebhookChannel_withPayload(t *testing.T) {
	const (
		orgName     = "acc-webhook-payload-org"
		projectName = "acc-webhook-payload-project"
		webhookURL  = "https://example.com/alerts"
	)
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testutil.PreCheck(t) },
		ProtoV6ProviderFactories: testutil.ProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckChannelDestroy(t, "uptrace_webhook_channel"),
		Steps: []resource.TestStep{
			{
				Config: testAccWebhookChannelConfigWithPayload(orgName, projectName, "acc-webhook-payload", webhookURL),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttrSet("uptrace_webhook_channel.test", "payload"),
				),
			},
			{
				Config:   testAccWebhookChannelConfigWithPayload(orgName, projectName, "acc-webhook-payload", webhookURL),
				PlanOnly: true,
			},
		},
	})
}

func TestAccWebhookChannel_disappearsOutOfBand(t *testing.T) {
	const (
		orgName     = "acc-webhook-disappear-org"
		projectName = "acc-webhook-disappear-project"
		webhookURL  = "https://example.com/alerts"
	)
	config := testAccWebhookChannelConfig(orgName, projectName, "acc-webhook-disappear", webhookURL)
	var channelID, projectID string

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testutil.PreCheck(t) },
		ProtoV6ProviderFactories: testutil.ProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckChannelDestroy(t, "uptrace_webhook_channel"),
		Steps: []resource.TestStep{
			{
				Config: config,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttrSet("uptrace_webhook_channel.test", "id"),
					testutil.CaptureAttr("uptrace_webhook_channel.test", "id", &channelID),
					testutil.CaptureAttr("uptrace_webhook_channel.test", "project_id", &projectID),
				),
			},
			{
				PreConfig: func() {
					deleteChannelOutOfBand(t, projectID, channelID)
				},
				Config: config,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttrSet("uptrace_webhook_channel.test", "id"),
					resource.TestCheckResourceAttr("uptrace_webhook_channel.test", "name", "acc-webhook-disappear"),
				),
			},
		},
	})
}

// TestAccWebhookChannel_refusedAtPlan pins the plan-time check against the
// server's validate routes: a URL whose scheme is not http or https is a rule
// only the server checks, and it fails the plan of an update, so no apply
// starts.
func TestAccWebhookChannel_refusedAtPlan(t *testing.T) {
	const (
		orgName     = "acc-webhook-refused-org"
		projectName = "acc-webhook-refused-project"
		webhookURL  = "https://example.com/alerts"
	)
	base := testAccWebhookChannelConfig(orgName, projectName, "acc-webhook-refused", webhookURL)
	refused := fmt.Sprintf(`
resource "uptrace_org" "test" {
  name = %q
}

resource "uptrace_project" "test" {
  org_id = uptrace_org.test.id
  name   = %q
}

resource "uptrace_webhook_channel" "test" {
  project_id = uptrace_project.test.id
  name       = "acc-webhook-refused"
  url        = "ftp://example.com/alerts"
}
`, orgName, projectName)

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testutil.PreCheck(t) },
		ProtoV6ProviderFactories: testutil.ProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckChannelDestroy(t, "uptrace_webhook_channel"),
		Steps: []resource.TestStep{
			{Config: base},
			{Config: refused, PlanOnly: true, ExpectError: regexp.MustCompile(`refuses this webhook channel`)},
			{Config: base, PlanOnly: true},
		},
	})
}

// TestAccWebhookChannel_keepsSettingsMadeOutsideTerraform gives a webhook a bearer token, a hidden
// URL and a payload through the API, as the UI does. A configuration that does not state them plans
// no change and keeps them through a rename, except an object payload, whose removal the plan shows.
// It verifies terraform:QS-4.
func TestAccWebhookChannel_keepsSettingsMadeOutsideTerraform(t *testing.T) {
	const (
		orgName     = "acc-webhook-auth-org"
		projectName = "acc-webhook-auth-project"
		webhookURL  = "https://example.com/alerts"
		addr        = "uptrace_webhook_channel.test"
	)
	unstated := func(name, url string) string {
		return testAccWebhookChannelConfig(orgName, projectName, name, url)
	}
	stated := func(name string) string {
		return fmt.Sprintf(`
resource "uptrace_org" "test" {
  name = %q
}

resource "uptrace_project" "test" {
  org_id = uptrace_org.test.id
  name   = %q
}

resource "uptrace_webhook_channel" "test" {
  project_id  = uptrace_project.test.id
  name        = %q
  url         = %q
  hide_url    = true
  auth_method = "bearer"
  token       = "acc-secret"
}
`, orgName, projectName, name, webhookURL)
	}
	var channelID, projectID string
	setOutside := func(name string, payload any) func() {
		return func() {
			updateWebhookOutOfBand(t, projectID, channelID, name, map[string]any{
				"url": webhookURL, "hideUrl": true, "authMethod": "bearer", "token": "acc-secret", "payload": payload,
			})
		}
	}
	stored := func(payload any) resource.TestCheckFunc {
		return func(*terraform.State) error {
			p := webhookParams(t, projectID, channelID)
			if p.AuthMethod != api.HTTPAuthMethodBearer || !p.HideURL || p.Token == "" || !reflect.DeepEqual(p.Payload, payload) {
				return fmt.Errorf("the server holds authMethod=%q hideUrl=%t, a token: %t and the payload %v, want bearer, true, true and %v",
					p.AuthMethod, p.HideURL, p.Token != "", p.Payload, payload)
			}
			return nil
		}
	}
	list := []any{"ops", "oncall"}

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testutil.PreCheck(t) },
		ProtoV6ProviderFactories: testutil.ProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckChannelDestroy(t, "uptrace_webhook_channel"),
		Steps: []resource.TestStep{
			{
				Config: unstated("acc-webhook-auth", webhookURL),
				Check: resource.ComposeAggregateTestCheckFunc(
					testutil.CaptureAttr(addr, "id", &channelID),
					testutil.CaptureAttr(addr, "project_id", &projectID),
				),
			},
			{
				PreConfig: setOutside("acc-webhook-auth", list),
				Config:    unstated("acc-webhook-auth", webhookURL),
				PlanOnly:  true,
			},
			{
				Config: unstated("acc-webhook-auth-unstated", webhookURL),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckNoResourceAttr(addr, "auth_method"),
					resource.TestCheckNoResourceAttr(addr, "hide_url"),
					stored(list),
				),
			},
			{
				// The server restores a masked token for the stored URL alone.
				Config:      unstated("acc-webhook-auth-unstated", webhookURL+"/moved"),
				PlanOnly:    true,
				ExpectError: regexp.MustCompile(`refuses this webhook channel`),
			},
			{
				PreConfig: setOutside("acc-webhook-auth-unstated", map[string]any{"source": "ui"}),
				Config:    unstated("acc-webhook-auth-unstated", webhookURL),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
					planRemoves{addr, map[string]any{"payload": `{"source":"ui"}`}},
				}},
				Check: stored(nil),
			},
			{
				Config: stated("acc-webhook-auth-renamed"),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(addr, "name", "acc-webhook-auth-renamed"),
					resource.TestCheckResourceAttr(addr, "url", webhookURL),
					resource.TestCheckResourceAttr(addr, "token", "acc-secret"),
					stored(nil),
				),
			},
			{Config: stated("acc-webhook-auth-renamed"), PlanOnly: true},
			{
				ResourceName:      addr,
				ImportState:       true,
				ImportStateVerify: true,
				// The server masks both on a read.
				ImportStateVerifyIgnore: []string{"url", "token"},
				ImportStateIdFunc:       importStateIDFunc(addr),
			},
		},
	})
}

// planRemoves checks that a plan updates the resource in place and changes each attribute from
// the given value to null.
type planRemoves struct {
	addr  string
	attrs map[string]any
}

func (c planRemoves) CheckPlan(_ context.Context, req plancheck.CheckPlanRequest, resp *plancheck.CheckPlanResponse) {
	for _, rc := range req.Plan.ResourceChanges {
		if rc.Address != c.addr {
			continue
		}
		before, _ := rc.Change.Before.(map[string]any)
		after, _ := rc.Change.After.(map[string]any)
		for name, want := range c.attrs {
			if !rc.Change.Actions.Update() || !reflect.DeepEqual(before[name], want) || after[name] != nil {
				resp.Error = fmt.Errorf("the plan (%v) changes %s of %s from %v to %v, want an update from %v to null",
					rc.Change.Actions, name, c.addr, before[name], after[name], want)
				return
			}
		}
		return
	}
	resp.Error = fmt.Errorf("the plan does not name %s", c.addr)
}

func parseChannelIDs(t *testing.T, projectIDStr, channelIDStr string) (projectID uint32, channelID uint64) {
	t.Helper()
	project, err := strconv.ParseUint(projectIDStr, 10, 32)
	if err != nil {
		t.Fatalf("invalid project ID %q: %v", projectIDStr, err)
	}
	channelID, err = strconv.ParseUint(channelIDStr, 10, 64)
	if err != nil {
		t.Fatalf("invalid channel ID %q: %v", channelIDStr, err)
	}
	return uint32(project), channelID
}

func updateWebhookOutOfBand(t *testing.T, projectIDStr, channelIDStr, name string, params map[string]any) {
	t.Helper()
	projectID, channelID := parseChannelIDs(t, projectIDStr, channelIDStr)
	raw, err := json.Marshal(map[string]any{"name": name, "type": "webhook", "params": params})
	if err != nil {
		t.Fatal(err)
	}
	var body api.NotificationChannelRequest
	if err := json.Unmarshal(raw, &body); err != nil {
		t.Fatal(err)
	}
	_, err = testutil.TestAccClient(t).API.UpdateNotificationChannel(context.Background(),
		api.UpdateNotificationChannelRequest{ProjectID: projectID, ChannelID: channelID}, body)
	if err != nil {
		t.Fatalf("updating channel %d through the API: %v", channelID, err)
	}
}

func webhookParams(t *testing.T, projectIDStr, channelIDStr string) api.WebhookParams {
	t.Helper()
	projectID, channelID := parseChannelIDs(t, projectIDStr, channelIDStr)
	out, err := testutil.TestAccClient(t).API.GetNotificationChannel(context.Background(),
		api.GetNotificationChannelRequest{ProjectID: projectID, ChannelID: channelID})
	if err != nil {
		t.Fatalf("reading channel %d: %v", channelID, err)
	}
	raw, err := json.Marshal(out.Channel)
	if err != nil {
		t.Fatal(err)
	}
	var channel struct {
		Params api.WebhookParams `json:"params"`
	}
	if err := json.Unmarshal(raw, &channel); err != nil {
		t.Fatal(err)
	}
	return channel.Params
}
