# Terraform Provider for Uptrace

Manage [Uptrace](https://uptrace.dev) organizations, projects, users, teams, monitors,
notification channels and routing rules with Terraform.

## Requirements

- [Terraform](https://developer.hashicorp.com/terraform/install) >= 1.0

## Quick start

A complete, ready-to-run example lives in [`examples/quickstart/`](examples/quickstart/). To try it:

```bash
cd examples/quickstart
terraform init
terraform plan -var="token=YOUR_API_TOKEN"
terraform apply -var="token=YOUR_API_TOKEN"
```

Or inline:

```hcl
terraform {
  required_providers {
    uptrace = {
      source = "uptrace/uptrace"
    }
  }
}

provider "uptrace" {
  endpoint = "https://api.uptrace.dev"
  token    = var.uptrace_token
}

resource "uptrace_org" "main" {
  name = "My Organization"
}

resource "uptrace_project" "api" {
  org_id         = uptrace_org.main.id
  name           = "api"
  span_retention = "30d"
}

resource "uptrace_project_token" "api" {
  project_id = uptrace_project.api.id
  name       = "default"
}
```

```bash
terraform init
terraform plan
terraform apply
```

## Provider configuration

| Argument   | Environment variable | Description              |
|------------|----------------------|--------------------------|
| `endpoint` | `UPTRACE_ENDPOINT`   | Uptrace API endpoint URL |
| `token`    | `UPTRACE_TOKEN`      | API authentication token |

Arguments take precedence over environment variables.

## Resources

### uptrace_org

Manages an organization.

| Field  | Type   | Required | Description                        |
|--------|--------|----------|------------------------------------|
| name   | string | yes      | Organization name. Updatable.      |
| budget | float  | no       | Budget limit. Updatable. Defaults to the server value when omitted; removing it later preserves the current value. |
| id     | string | computed |                                    |

### uptrace_project

Manages a project scoped under an organization.

| Field                  | Type   | Required | Description                                                      |
|------------------------|--------|----------|------------------------------------------------------------------|
| org_id                 | string | yes      | Organization ID. Forces replacement on change.                   |
| name                   | string | yes      | Project name. Updatable.                                         |
| group_by_env           | bool   | no       | Group spans by environment. Updatable.                           |
| group_funcs_by_service | bool   | no       | Group functions by service. Updatable.                           |
| skip_message_attrs     | bool   | no       | Read no `key=value` pairs from a message that no grouping rule matches. Omitted keeps the project's setting. Requires an app version v2.1.0 or later. |
| ha_replica_labels      | list   | no       | Attribute keys that name the replica of an HA Prometheus pair, at most 8. `[]` names none; omitted keeps the project's labels. Requires an app version v2.1.0 or later. |
| semconv_version        | string | no       | One of `none`, `v1.25.0`, `v1.33.0`.                            |
| skip_monitor_status_emails   | bool | no   | Send no email when a monitor of the project changes status.     |
| skip_monitor_disabled_emails | bool | no   | Send no email when the server disables a monitor of the project. |
| skip_monitor_failing_emails  | bool | no   | Send no email when the checks of the project's monitors keep failing, and none when they work again. Omitted keeps the project's setting. Requires an app version v2.3.0 or later. |
| span_time_range        | string | no       | Default query time range for spans (e.g. `"24h"`).              |
| log_time_range         | string | no       | Default query time range for logs.                               |
| event_time_range       | string | no       | Default query time range for events.                             |
| span_retention         | string | no       | Data retention for spans (e.g. `"30d"`, `"4w"`). Server minimum applies. |
| log_retention          | string | no       | Data retention for logs.                                         |
| event_retention        | string | no       | Data retention for events.                                       |
| metric_retention       | string | no       | Data retention for metrics.                                      |
| profile_retention      | string | no       | Data retention for profiles.                                     |
| id                     | string | computed |                                                                  |

Duration strings accept `ns`, `us`, `ms`, `s`, `m`, `h`, `d` (day), and `w` (week).

### uptrace_project_token

Manages an ingest token for a project.

| Field      | Type   | Required | Description                                               |
|------------|--------|----------|-----------------------------------------------------------|
| project_id | string | yes      | Project ID. Forces replacement on change.                 |
| name       | string | no       | Token name. Updatable. Removing it clears the name.       |
| id         | string | computed |                                                           |
| token      | string | computed | Sensitive. The generated ingest token.                    |
| dsn        | string | computed | Sensitive. Ingest URL with the token embedded.            |

Import: `terraform import uptrace_project_token.x <project_id>:<token_id>`

### uptrace_org_member

Makes the person at an email address a member of an organization with a role and a set of
teams. A person who is not a member gets an invitation email, and the membership stays
`pending` until they accept it; it is then `active`. An existing and a missing account get the
same invitation. A change of the role or the teams of a pending membership sends no new email.
Requires an app version that serves `/internal/v1/orgs/{org_id}/members/by-email`.

| Field       | Type        | Required | Description                                                                  |
|-------------|-------------|----------|------------------------------------------------------------------------------|
| org_id      | string      | yes      | Organization ID. Forces replacement on change.                               |
| email       | string      | yes      | Lowercase, trimmed. Forces replacement on change.                            |
| role        | string      | yes      | One of `owner`, `admin`, `member`, `viewer`, `billing_manager`, `collaborator`. Updatable. |
| team_ids    | set(string) | no       | The exact set of teams of the person. Empty when omitted. Updatable.         |
| project_overrides | map(string) | no | Project ID to `none`, `view`, `edit` or `admin`. When set, the exact overrides; omitted, left as they are. Updatable. |
| status      | string      | computed | `pending` or `active`.                                                       |
| org_user_id | string      | computed | OrgUser ID of an active membership; null while pending.                      |
| id          | string      | computed | `<org_id>:<email>`.                                                          |

`team_ids` is authoritative: do not also manage the same person with `uptrace_team_user`.
Destroy removes the member, or cancels the invitation. When the invitation expires or is
canceled, the next plan creates it again.

`project_overrides` sets the person's level on single projects, in place of the level the
role grants on every project. `none` keeps the person out of a project, and it is the only
way to do so: a team only adds access. A higher level raises the person on the project. A
level below the role's is refused: an `admin` takes only `admin` or `none`. An `owner` keeps
every permission and takes only `admin`. The plan refuses any other level when the project
IDs are known. When a key is the ID of a project that the same apply creates, as in the
example below, the apply refuses it. While the membership is pending, the invitation holds
the overrides, and the person gets them on acceptance.

- **Omitted**, the provider neither sends nor reads the overrides, so the ones set in the UI,
  through the API or by the app upgrade that turned a team at `none` into denies stay as
  they are.
- **Set**, the map is the exact set: `{}` removes every override, and an override set
  outside Terraform shows as drift.
- **After an import**, the state holds the overrides on the server. A configuration that
  omits the attribute then plans to stop managing them; that apply leaves the server as it is.
- **A promotion in the UI** deletes the overrides below the new role. Terraform plans both
  the role and the overrides back, and one apply restores both.

`project_overrides` requires an app version that serves `projectOverrides` on
`/internal/v1/orgs/{org_id}/members/by-email`.

**Example -- keep a member out of one project:**

```hcl
resource "uptrace_org_member" "bob" {
  org_id = uptrace_org.main.id
  email  = "bob@example.com"
  role   = "viewer"

  project_overrides = {
    (uptrace_project.billing.id) = "none"
    (uptrace_project.web.id)     = "edit"
  }
}
```

Import: `terraform import uptrace_org_member.x <org_id>:<email>`

**Example -- invite a person to an organization and a team:**

```hcl
resource "uptrace_org_member" "alice" {
  org_id   = uptrace_org.main.id
  email    = "alice@example.com"
  role     = "admin"
  team_ids = [uptrace_team.platform.id]
}
```

### data.uptrace_org_member

Reads one person's membership of an organization by the email address, without managing it.
Use it for the `org_user_id` of a member that the configuration does not manage, such as the
provider's own account, which owns each organization it creates. The read fails when the
address has no membership and no live invitation, and for a membership that an SSO provider
is bound to, which is not read by email. Requires org admin.

| Field       | Type        | Required | Description                                                  |
|-------------|-------------|----------|--------------------------------------------------------------|
| org_id      | string      | yes      | Organization ID.                                             |
| email       | string      | yes      | Lowercase, trimmed.                                          |
| role        | string      | computed | The organization role.                                       |
| team_ids    | set(string) | computed | The teams of the person.                                     |
| status      | string      | computed | `pending` or `active`.                                       |
| org_user_id | string      | computed | OrgUser ID of an active membership; null while pending.      |
| id          | string      | computed | `<org_id>:<email>`.                                          |

### uptrace_user

**Deprecated:** use `uptrace_org_member`. This resource is removed in the next major version.

Invites a user to Uptrace. The backend sends an account-invitation email. If the email already
belongs to a confirmed user, the existing user is adopted (no duplicate is created).

| Field | Type   | Required | Description                                               |
|-------|--------|----------|-----------------------------------------------------------|
| email | string | yes      | Lowercase, trimmed. Forces replacement on change.         |
| id    | string | computed | Numeric user ID.                                          |

Delete removes the resource from state only -- the underlying user remains on the server.

### uptrace_org_user

**Deprecated:** use `uptrace_org_member`. This resource is removed in the next major version.
To move a membership, import it with `terraform import uptrace_org_member.x <org_id>:<email>`,
then run `terraform state rm` on the `uptrace_org_user` before you remove it from the
configuration: a destroy of `uptrace_org_user` removes the member.

Manages an existing organization membership by its OrgUser ID: reads it, changes its role, and
removes it. It cannot create one: the server no longer attaches a user to an organization by
user ID, so a plan that adds an instance, or replaces one after a change of `org_id` or
`user_id`, fails. A membership already in the state, or an imported one, keeps working.

| Field   | Type   | Required | Description                                                                    |
|---------|--------|----------|--------------------------------------------------------------------------------|
| org_id  | string | yes      | Organization ID. A change fails the plan.                                      |
| user_id | string | yes      | User ID of the member. A change fails the plan.                                |
| role    | string | yes      | One of `owner`, `admin`, `member`, `viewer`, `billing_manager`, `collaborator`. Updatable. |
| id      | string | computed | OrgUser ID. Pass to `uptrace_team_user.org_user_id`.                           |

Import: `terraform import uptrace_org_user.x <org_id>:<org_user_id>`

### uptrace_team

Manages a team within an organization. Teams are a **Premium** feature.

| Field      | Type   | Required | Description                                                    |
|------------|--------|----------|----------------------------------------------------------------|
| org_id     | string | yes      | Organization ID. Forces replacement on change.                 |
| name       | string | yes      | Team name (1-255 characters). Updatable.                       |
| perm_level | string | no       | One of `view`, `edit`, `admin`. A team only adds access. Server fills the default when omitted. |
| id         | string | computed |                                                                |

Import: `terraform import uptrace_team.x <org_id>:<team_id>`

**Upgrading from a team at `none`.** A team no longer holds `none`, and the provider refuses
`perm_level = "none"`. The app upgrade raised each team at `none` to `view`, unlinked its
projects, and moved its denies onto its members: each viewer and admin it kept out holds an
override at `none` on the project. To keep the denies in the configuration:

1. Set `perm_level` to `view`, or remove it.
2. Remove the `uptrace_team_project` resources of the team. Otherwise the next apply links the
   projects again, and the team gives `view` on the projects it denied to each of its members
   who holds no override there.
3. Set `project_overrides = { <project_id> = "none" }` on the `uptrace_org_member` of each
   person the team kept out.

### uptrace_team_project

Grants a team access to a project. All fields force replacement (no in-place update).

| Field      | Type   | Required | Description                           |
|------------|--------|----------|---------------------------------------|
| org_id     | string | yes      | Organization ID.                      |
| team_id    | string | yes      | Team ID.                              |
| project_id | string | yes      | Project ID.                           |
| id         | string | computed | Equals `project_id`.                  |

Import: `terraform import uptrace_team_project.x <org_id>:<team_id>:<project_id>`

### uptrace_team_user

Adds an organization user to a team. All fields force replacement. Do not use it for a person
that `uptrace_org_member` manages: its `team_ids` is the exact set of that person's teams.

| Field       | Type   | Required | Description                                     |
|-------------|--------|----------|-------------------------------------------------|
| org_id      | string | yes      | Organization ID.                                |
| team_id     | string | yes      | Team ID.                                        |
| org_user_id | string | yes      | OrgUser ID (from `data.uptrace_org_member`).    |
| id          | string | computed | Equals `org_user_id`.                           |

Import: `terraform import uptrace_team_user.x <org_id>:<team_id>:<org_user_id>`

**Example -- put the owner of an organization in a team:**

```hcl
data "uptrace_org_member" "owner" {
  org_id = uptrace_org.main.id
  email  = "owner@example.com"
}

resource "uptrace_team_user" "owner_platform" {
  org_id      = uptrace_org.main.id
  team_id     = uptrace_team.platform.id
  org_user_id = data.uptrace_org_member.owner.org_user_id
}
```

### Notification channels

Each notification-channel type is its own resource. All share a common set of fields plus
type-specific configuration. A channel delivers the alerts that a routing rule
([`uptrace_routing_rule`](#uptrace_routing_rule)) sends it, and no other.

**Shared fields:**

| Field       | Type         | Required | Description                                                           |
|-------------|--------------|----------|-----------------------------------------------------------------------|
| project_id  | string       | yes      | Project ID. Forces replacement on change.                             |
| name        | string       | yes      | Channel name. Updatable.                                              |
| id          | string       | computed |                                                                       |
| status      | string       | computed | One of `delivering`, `paused`, `disabled`, `draft`.                  |

**Type-specific fields:**

| Resource                         | Fields                                                                                                                           |
|----------------------------------|----------------------------------------------------------------------------------------------------------------------------------|
| `uptrace_email_channel`          | `everyone` (bool), or `team_ids` / `user_ids` (sets of IDs). Set `everyone`, or at least one list; only project members get the email. |
| `uptrace_slack_channel`          | `auth_method` (`webhook` or `token`), `webhook_url`, `token`, `channel`. Required fields depend on `auth_method`; unused ones are sent empty. |
| `uptrace_google_chat_channel`    | `webhook_url`                                                                                                                    |
| `uptrace_mattermost_channel`     | `webhook_url`                                                                                                                    |
| `uptrace_teams_channel`          | `webhook_url`                                                                                                                    |
| `uptrace_pagerduty_channel`      | `routing_key`, `severity` (`critical`, `error`, `warning`, `info`)                                                               |
| `uptrace_opsgenie_channel`       | `api_key`, `priority` (`P1`-`P5`); optional `api_provider` (`opsgenie` default, `jsm`, `custom`), `endpoint` (for `custom`)         |
| `uptrace_telegram_channel`       | `chat_id` (int64)                                                                                                                |
| `uptrace_pushover_channel`       | `token`, `user_key`; optional `priority` (int, -2 to 2), `sound`                                                                |
| `uptrace_webhook_channel`        | `url`; optional `hide_url` (bool), `auth_method` (`none`, `basic_auth`, `bearer`), `username`, `password`, `token`, `payload` (JSON string -- use `jsonencode()`). Omitted `hide_url` or `auth_method` keeps the channel's setting; `auth_method = "none"` removes the authentication |
| `uptrace_alertmanager_channel`   | `url`; optional `auth_method` (`none`, `basic_auth`, `bearer`), `username`, `password`, `token`                                  |
| `uptrace_incidentio_channel`     | `url`, `api_key`                                                                                                                 |
| `uptrace_servicenow_channel`     | `url`, `username`, `password`; optional `category`, `subcategory`, `impact` (`1`-`3`), `urgency` (`1`-`3`), `severity` (`1`-`5`), `caller_id`, `group`, `assigned_to`, `opened_by`, `notify` (`1` or `2`), `due_date` |

Import any channel: `terraform import uptrace_<type>_channel.x <project_id>:<channel_id>`

**Example -- Slack webhook:**

```hcl
resource "uptrace_slack_channel" "alerts" {
  project_id = uptrace_project.api.id
  name       = "alerts-slack"

  auth_method = "webhook"
  webhook_url = "https://hooks.slack.com/services/T00/B00/XXXX"
}
```

### Monitors

Each monitor type is its own resource, as each has its own API route and params:

| Resource                    | Fires when                                                         |
|-----------------------------|--------------------------------------------------------------------|
| `uptrace_threshold_monitor` | the value leaves a fixed range (`min_value`, `max_value`)         |
| `uptrace_anomaly_monitor`   | the value leaves the range the detector learned for the series    |
| `uptrace_outlier_monitor`   | one series strays from its peers                                   |
| `uptrace_forecast_monitor`  | the value is projected to leave a range within `horizon`          |
| `uptrace_error_monitor`     | a new error group appears                                          |
| `uptrace_slo_monitor`       | an SLO rule fires, such as a burn rate                             |

**Shared fields:**

| Field             | Type        | Required | Description                                                                 |
|-------------------|-------------|----------|-----------------------------------------------------------------------------|
| project_id        | string      | yes      | Project ID. Forces replacement on change.                                   |
| name              | string      | yes      | Monitor name; may hold template variables such as `{{ .Attrs.host_name }}`. |
| description       | string      | no       | Alert description sent with each notification.                              |
| trend_agg_func    | string      | no       | `sum`, `avg`, `median` or `last`. Server default when omitted.              |
| trend_sensitivity | string      | no       | `very_low` to `very_high`. Server default when omitted.                     |
| repeat_interval   | object      | no       | `{ strategy, interval, min, max }`: `default`, `fixed` (`interval`), `linear` or `exponential` (`min`, `max`). |
| id                | string      | computed |                                                                             |
| status            | string      | computed | `active`, `paused`, `firing`, `no_data`, `warming_up` or `disabled`.         |

Durations are strings such as `"90s"`, `"5m"` or `"30d"`.

A monitor names no channel: a routing rule ([`uptrace_routing_rule`](#uptrace_routing_rule))
chooses the channels its alerts are delivered to.

**`params` of the metric-based monitors** (threshold, anomaly, outlier, forecast):

| Field             | Type            | Required | Description                                                       |
|-------------------|-----------------|----------|-------------------------------------------------------------------|
| metrics           | list of objects | yes      | `{ name, alias }`; the alias is `$` followed by an identifier.    |
| query             | string          | yes      | MQL expression that produces the monitored value.                 |
| column            | object          | no       | `{ name, unit }`: the result column to evaluate.                  |
| resolution        | string          | no       | Width of one evaluated point.                                     |
| num_eval_points   | number          | no       | How many recent points each check evaluates.                      |
| window_rule       | string          | no       | `at_all_times`, `at_least`, `on_average` or `in_total`.           |
| min_breach_points | number          | no       | Breaching points the `at_least` rule needs.                       |
| absent_points     | string          | no       | A missing point counts as `zero`, is `ignore`d, or breaches (`alert`). |
| absent_resolve_after | string       | no       | Under `alert`, how long a series may stay missing before its alert resolves, `1h` to `30d`. Defaults to `1d`. |
| time_offset       | string          | no       | How far back the evaluated window ends.                           |

Type-specific `params`:

- threshold: `min_value`, `max_value`, `recovery { min_value, max_value }`.
- anomaly: `preset`, `sensitivity`, `direction`, `seasonality`, `min_volume`, `min_change`.
- outlier: `min_peers`, `min_change`, `sensitivity`, `direction`, `keep_firing_for`.
- forecast: `min_value`, `max_value`, `seasonality`, `horizon`.
- error: `metrics`, `query` and `quiet_resolve_after`: how long an alert's group may report no
  error before its alert resolves, `1h` to `30d`. Defaults to `14d`.
- slo: `metrics`, `good_query`, `total_query`, `grouping`, `resolution`, `target`, `window_kind`,
  `rolling_window`, and `rules`, each `{ name, priority, type }` plus `long_window`, `short_window`,
  `factor` for `burn_rate` or `consumed_bound` for `budget_consumed`, and `min_total`.

The server normalizes an MQL query (an alias gains `{}`); the resource keeps the configured
spelling, so a refresh shows no diff. A query changed outside Terraform, in the UI or through the
API, shows in the plan, and an apply sets it back to the configured one. After an upgrade from
v0.3.0 or older, the first plan may show a query diff that is only the server's spelling of the same
query; the next apply clears it.

Import any monitor: `terraform import uptrace_<type>_monitor.x <project_id>:<monitor_id>`. Importing
a monitor into the resource of another type fails and names the right one.

### uptrace_routing_rule

Delivers the events of the alerts it matches, or the incidents it matches, to notification channels.
An alert matches when its monitor is in the rule's scope, it satisfies every one of its `matchers`,
and the `expression` holds. Every active rule that matches delivers, so rules have no order. A rule
paused in Uptrace delivers nothing until it resumes, and this resource does not show the pause.
Requires an app version that serves `/internal/v1/projects/{project_id}/routing-rules`. A rule with
`subject = "incident"` also requires one that serves `subject` on them.

| Field        | Type            | Required | Description                                                                 |
|--------------|-----------------|----------|-----------------------------------------------------------------------------|
| project_id   | string          | yes      | Project ID. Forces replacement on change.                                   |
| name         | string          | yes      | Rule name. Updatable.                                                       |
| subject      | string          | no       | What the rule notifies about: `alert` or `incident`. Defaults to `alert`.   |
| all_monitors | bool            | no       | Put every monitor of the project in scope. Defaults to `false`.             |
| monitor_ids  | set(string)     | no       | The monitors in scope: one at least when `all_monitors` is `false`, none when it is `true`. |
| matchers     | list of objects | no       | `{ key, op, value }` matchers, combined as AND. Empty when omitted: no condition. |
| channel_ids  | set(string)     | yes      | The channels to deliver to, such as `uptrace_slack_channel.x.id`: one at least. |
| expression   | string          | no       | A condition over the monitor and the alert, tested after the matchers. None in a rule about incidents. |
| id           | string          | computed |                                                                             |

A matcher reads `key`: `alert.priority`, `alert.monitor_tag`, `alert.type`, `alert.symptom`,
`alert.category`, or the key of an alert attribute such as `service_name`. `op` is one of:

| op                       | value                       | Holds when the alert                         |
|--------------------------|-----------------------------|----------------------------------------------|
| `=`, `!=`                | one value at least          | has, or has not, a value of the key in value |
| `~`                      | one RE2 regular expression  | has a value of the key that matches it       |
| `exists`, `not exists`   | none                        | has, or has not, a value of the key          |

`alert.priority` takes `=` and `!=` with `info`, `low`, `medium` and `high`;
`alert.type` takes `=` and `!=` with `threshold`, `anomaly`, `outlier`, `forecast`, `error` and
`slo`; `alert.symptom` takes `=` and `!=` with `availability`, `redundancy`, `latency`, `errors`,
`saturation`, `staleness` and `throughput`; `alert.category` takes `=` and `!=` with
`server_application`, `client_application`, `database`, `network`, `infrastructure` and
`external_dependency`; `alert.monitor_tag` takes every op but `~`. An alert with no symptom or no
category satisfies `!=` of that key and not `=`. A model has 3 seconds to classify an
alert before its first notification. When none answers in that time, and no alert policy sets the
values, a rule with `=` does not deliver that notification.

A rule with `subject = "incident"` reads `incident.priority`, the priority of the incident, which takes
`=` and `!=` with the values of `alert.priority`, and the attributes and `alert.monitor_tag` of the
alerts in the incident. It reads no other `alert.` key of the list above. The incident matches when one
of its alerts satisfies every matcher and is of a monitor in scope. With `all_monitors = true` and no
matcher other than `incident.priority`, it matches also when it holds no alert. So `service_name` `!=` `api` holds
when one alert is not of `api`, even when another one is.

The `expression` is the language of the channel `condition` of v0.4.0, such as `"team:backend" in monitorTags()`.

Import: `terraform import uptrace_routing_rule.x <project_id>:<routing_rule_id>`

**Example -- page on the high alerts of one monitor:**

```hcl
resource "uptrace_routing_rule" "pager" {
  project_id  = uptrace_project.api.id
  name        = "Page on high API errors"
  monitor_ids = [uptrace_error_monitor.api.id]

  matchers = [
    { key = "alert.priority", op = "=", value = ["high"] },
  ]

  channel_ids = [uptrace_pagerduty_channel.oncall.id]
}
```

## Upgrading to v0.5.0

v0.5.0 moves alert routing from the channels and the monitors to `uptrace_routing_rule`. It
removes these attributes:

- from each `uptrace_<type>_channel`: `priorities`, `match_all`, `monitor_ids` and `condition`;
- from each `uptrace_<type>_monitor`: `channel_ids`.

A configuration that still sets one fails with "Unsupported argument". The provider upgrades the
state of each channel and monitor and drops the attributes from it, so once the configuration no
longer sets them, the plan shows no change for those resources.

Upgrade the app before the provider. v0.5.0 sends no `priorities` when it creates or updates a
channel, and an app version that does not serve
`/internal/v1/projects/{project_id}/routing-rules` refuses such a request.

The app upgrade that brings routing rules converted the routing of each channel that could deliver
something into a routing rule of its own, named as the channel: `match_all` became `all_monitors`, the channel's
`monitor_ids` and the monitors whose `channel_ids` named it became `monitor_ids`, `priorities`
became an `alert.priority` matcher, and `condition` became `expression`. Alerts keep reaching the
same channels. To manage these rules with Terraform:

1. Remove the routing attributes from the channels and the monitors.
2. Write an `uptrace_routing_rule` for each converted rule, and import it rather than create a
   new one: the converted rule keeps delivering what it matches, so a narrower rule beside it
   would not narrow the delivery. `GET /internal/v1/projects/{project_id}/routing-rules` lists the
   rules of a project with their IDs.
3. Run `terraform plan` and check that it plans no change.

A channel that named no priority, or that matched no monitor, delivered nothing, so the upgrade
made no rule for it, and it still delivers nothing until a rule names it.

**Example -- a channel of v0.4.0 and its configuration in v0.5.0:**

```hcl
# v0.4.0
resource "uptrace_slack_channel" "alerts" {
  project_id  = uptrace_project.api.id
  name        = "alerts-slack"
  priorities  = ["high", "medium"]
  match_all   = false
  monitor_ids = [uptrace_error_monitor.api.id]
  condition   = "\"team:backend\" in monitorTags()"

  auth_method = "webhook"
  webhook_url = "https://hooks.slack.com/services/T00/B00/XXXX"
}
```

```hcl
# v0.5.0
resource "uptrace_slack_channel" "alerts" {
  project_id = uptrace_project.api.id
  name       = "alerts-slack"

  auth_method = "webhook"
  webhook_url = "https://hooks.slack.com/services/T00/B00/XXXX"
}

resource "uptrace_routing_rule" "alerts" {
  project_id  = uptrace_project.api.id
  name        = "alerts-slack"
  monitor_ids = [uptrace_error_monitor.api.id]
  expression  = "\"team:backend\" in monitorTags()"

  matchers = [
    { key = "alert.priority", op = "=", value = ["high", "medium"] },
  ]

  channel_ids = [uptrace_slack_channel.alerts.id]
}
```

```bash
terraform import uptrace_routing_rule.alerts <project_id>:<routing_rule_id>
```

Until the provider's 1.0, the app accepts the routing attributes that v0.4.0 sends, but they route
nothing: a save ignores them. The app answers them with values derived from the routing rules:

- A channel's `match_all`, `monitor_ids`, `priorities` and `condition` come from its own routing
  rule, the one the upgrade converted from the channel, and are `false` and empty for a channel
  that has none.
- A monitor's `channel_ids` lists the channels of the routing rules whose `monitor_ids` name the
  monitor. A rule with `all_monitors` names no monitor, so it does not count.

v0.4.0 compares these answers with the configuration. In the cases below it plans a change on every
run, and the apply ends in "Provider produced inconsistent result after apply".

Where the configuration states the routing it had before the app upgrade, only the plan is wrong:
the alerts follow the routing rules.

- A monitor whose `channel_ids` names a channel that had `match_all = true`, the default. The
  upgrade turned the channel into a rule with `all_monitors`, so the monitor reads back without the
  channel. The same holds for a channel the upgrade made no rule for.
- A channel that sets `monitor_ids` and keeps `match_all = true`. Its own routing rule covers every
  monitor and names none, so the channel reads back an empty `monitor_ids`.
- A channel whose own routing rule was edited or deleted, and a channel the upgrade made no rule
  for.

Where the configuration changes the routing after the app upgrade, the change is also lost, and
**alerts can go undelivered**:

- A channel with `match_all = false` that gets another ID in `monitor_ids`, such as that of a new
  monitor. The channel does not deliver the alerts of that monitor.
- A monitor, new or not, that gets another channel in `channel_ids`. The channel delivers the alerts
  of that monitor only if a routing rule already sends them to it, such as one with `all_monitors`.
- A channel whose `match_all`, `priorities` or `condition` changes, and an ID removed from
  `monitor_ids` or `channel_ids`. The channel delivers what it delivered before the change.
- A new channel. It has no routing rule, so it delivers nothing.

Upgrade the provider right after the app. To stay on v0.4.0 meanwhile:

- To change what a channel with its own routing rule delivers, first edit that rule in the UI or
  through the API. v0.4.0 reads `match_all`, `monitor_ids`, `priorities` and `condition` of the
  channel from the rule, and `channel_ids` of each monitor that the rule names, so an edit after the
  next two steps can bring the error back.
- Remove `channel_ids` from a monitor and `monitor_ids` from a channel that fail as above, or that
  the edit changed: v0.4.0 reads nothing back into either one when the configuration leaves it out.
  This stops the error alone; it delivers no alert.
- Set `match_all`, `priorities` and `condition` of a channel that fails as above to what the app
  answers, which `terraform plan` shows as the old values. For a channel with no own routing rule,
  such as a new one, that is `match_all = false`, `priorities = []` and no `condition`. This too
  stops the error alone.
- After a create that failed as above, correct the attributes and run `terraform untaint` on the
  resource before the next apply. The monitor or channel exists in the app, but Terraform marks it
  as tainted, so the next apply would replace it under a new ID, and a routing rule that named the
  old ID would not name the new one.
- Then make each other routing change in the routing rules, in the UI or through the API. For a new
  monitor, add it to a rule that names the channel. For a new channel, add it to a rule that covers
  the monitors. If the channel still sets `monitor_ids`, or the monitor `channel_ids`, remove that
  attribute as above.

## Importing existing resources

To bring existing Uptrace resources under Terraform management, use `terraform import`.
The import ID format is listed under each resource above.

```bash
terraform import uptrace_org.main 123
terraform import uptrace_project.api 456
terraform import uptrace_slack_channel.alerts 456:789
```

## Contributing

See [CONTRIBUTING.md](CONTRIBUTING.md) for building from source, running tests, and development
setup.

github.com/uptrace/terraform-provider-uptrace is a mirror. The provider is developed in the
Uptrace application repository, and the CI of that repository copies each change here. A pull
request on the mirror is not merged directly: a maintainer moves the change into the application
repository.
