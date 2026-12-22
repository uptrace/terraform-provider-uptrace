# Quickstart

This example creates an organization, a project with 30-day span retention, an ingest token,
an error monitor, a webhook notification channel, and a routing rule that delivers the high and
medium alerts of every monitor to the webhook.

## Usage

Set your API token (get one from [Uptrace](https://app.uptrace.dev)):

```bash
export TF_VAR_token="YOUR_API_TOKEN"
```

Then run:

```bash
terraform init
terraform plan
terraform apply
```

To retrieve the project ingest DSN:

```bash
terraform output -raw project_dsn
```

Pass the DSN to your OpenTelemetry SDK to start sending telemetry data.

## Variables

| Name          | Description                       | Default                    |
|---------------|-----------------------------------|----------------------------|
| `endpoint`    | Uptrace API endpoint URL          | `https://api.uptrace.dev`  |
| `token`       | API authentication token          | —                          |
| `webhook_url` | URL to receive alert notifications | `https://example.com/hooks/alert` |

## Customization

- To change the alerting destination, replace the `uptrace_webhook_channel` resource with any
  other channel type (Slack, PagerDuty, Telegram, etc.), and name it in the routing rule's
  `channel_ids`. See the [provider docs](../../README.md#notification-channels) for all
  options.
- To choose which alerts are delivered, change the `uptrace_routing_rule`: see
  [routing rules](../../README.md#uptrace_routing_rule).
- To remove alerting entirely, delete the `uptrace_error_monitor`, `uptrace_webhook_channel` and
  `uptrace_routing_rule` resources and the `webhook_url` variable.
