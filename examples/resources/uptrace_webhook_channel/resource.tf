resource "uptrace_org" "example" {
  name = "My Organization"
}

resource "uptrace_project" "example" {
  org_id = uptrace_org.example.id
  name   = "api"
}

resource "uptrace_webhook_channel" "example" {
  project_id = uptrace_project.example.id
  name       = "alerts-webhook"
  priorities = ["high"]
  url        = "https://example.com/hooks/alert"

  payload = jsonencode({
    source   = "uptrace"
    severity = "high"
  })

  # The endpoint takes every notification of an alert storm. Omit rate_limit for
  # the default of 100 an hour with a burst of 20.
  rate_limit = {
    mode     = "custom"
    per_hour = 3600
    burst    = 200
  }
}
