resource "uptrace_org" "example" {
  name = "My Organization"
}

resource "uptrace_project" "example" {
  org_id = uptrace_org.example.id
  name   = "api"
}

resource "uptrace_error_monitor" "example" {
  project_id = uptrace_project.example.id
  name       = "Errors"

  params = {
    metrics = [{ name = "uptrace_tracing_logs", alias = "$logs" }]
    query   = "sum($logs) | where _system in (\"log:error\", \"log:fatal\")"
  }
}

resource "uptrace_pagerduty_channel" "oncall" {
  project_id  = uptrace_project.example.id
  name        = "oncall"
  routing_key = "R01ABCDEFGHIJKLMN"
  severity    = "error"
}

resource "uptrace_slack_channel" "alerts" {
  project_id  = uptrace_project.example.id
  name        = "alerts"
  auth_method = "webhook"
  webhook_url = "https://hooks.slack.com/services/T00/B00/XXXX"
}

# Page on the high-priority alerts of one monitor, for the API services only.
resource "uptrace_routing_rule" "pager" {
  project_id  = uptrace_project.example.id
  name        = "Page on high API errors"
  monitor_ids = [uptrace_error_monitor.example.id]

  matchers = [
    { key = "alert.priority", op = "=", value = ["high"] },
    { key = "service_name", op = "~", value = ["^api-"] },
  ]

  channel_ids = [uptrace_pagerduty_channel.oncall.id]
}

# Send every alert of the monitors tagged team:backend to Slack.
resource "uptrace_routing_rule" "backend" {
  project_id   = uptrace_project.example.id
  name         = "Backend alerts"
  all_monitors = true

  matchers = [
    { key = "alert.monitor_tag", op = "=", value = ["team:backend"] },
  ]

  channel_ids = [uptrace_slack_channel.alerts.id]
}

# Tell Slack about every high-priority incident with an alert of the services checkout or cart.
resource "uptrace_routing_rule" "incidents" {
  project_id   = uptrace_project.example.id
  name         = "High checkout incidents"
  subject      = "incident"
  all_monitors = true

  matchers = [
    { key = "incident.priority", op = "=", value = ["high"] },
    { key = "service_name", op = "=", value = ["checkout", "cart"] },
  ]

  channel_ids = [uptrace_slack_channel.alerts.id]
}
