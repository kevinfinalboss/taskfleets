# taskfleets

Lightweight, Kubernetes-native runbooks. Define an operational task once, with
typed parameters, and run it on demand in its own pod, with its own
permissions.

> **Status: early development.** Runs, steps, the web UI, approvals,
> schedules, webhooks, API tokens and notifications work. APIs may change.

## Why

Tools like Rundeck solve "let people run ops tasks safely", but they bring a
JVM, a database and their own idea of hosts and permissions. taskfleets keeps
everything in Kubernetes:

- **Runbooks are CRDs.** Keep them in Git, review them like code.
- **Every run is a pod.** Isolated, with logs and a timeout; retries only
  when you ask for them.
- **Steps.** Several scripts in order, each in its own pod, with outputs
  handed to the next, cleanup steps that run on failure, and steps that run
  other runbooks.
- **Secrets stay secret.** Secret params and variables never land in the
  `Run`, and their values are masked in the logs.
- **Least privilege per runbook.** Each runbook names its own service account;
  without one, its pod gets no API access at all.
- **No database.** State lives in `Runbook`, `Run` and `Schedule` objects.
- **Approvals.** A runbook can hold every run until someone else approves it.
- **Schedules.** Run a runbook on a cron, in any time zone.
- **Webhooks.** Alertmanager, CI or anything else starts runs by calling a
  URL with a token, with params read from the request body.
- **API tokens.** Personal tokens for scripts and pipelines, with the role of
  their owner.
- **Notifications.** Discord, Slack or any webhook, when a run waits for
  approval, succeeds or fails.
- **A web UI for the people who run them.** Pick a runbook, fill in a form
  built from its parameters, and watch the logs live.
- **Demo mode.** `--demo` simulates runs without executing anything, for public
  demos and tests.

## How it works

```
Runbook (what to run, which params)      Run (one execution, with values)
            \                                   /
             └──────── taskfleets controller ──┘
                              │ validates params, creates
                              ▼
                     Job → pod (sh -ec script, TF_PARAM_* env)
                              │ watches
                              ▼
   Run status: Pending → (AwaitingApproval) → Running → Succeeded / Failed
```

A run fails before starting when its parameters are invalid or its runbook does
not exist, and the message lists every problem at once. Finished runs beyond the
runbook's `historyLimit` are deleted, oldest first.

Rejected and cancelled runs end as `Failed`, with reason `Rejected` or
`Cancelled`. Cancelling a running run deletes its Job and pod. The controller
also records Kubernetes Events on each run (started, approved, rejected,
cancelled, finished), so `kubectl describe run` tells the whole story.

## Example

```yaml
apiVersion: taskfleets.com/v1alpha1
kind: Runbook
metadata:
  name: hello
spec:
  description: Says hello, to show parameters reaching the script.
  params:
    - name: who
      required: true
      pattern: "^[a-zA-Z ]+$"
    - name: mood
      type: choice
      choices: [happy, grumpy]
      default: happy
  script: |
    echo "hello, $TF_PARAM_WHO"
    echo "today I am $TF_PARAM_MOOD"
---
apiVersion: taskfleets.com/v1alpha1
kind: Run
metadata:
  generateName: hello-
spec:
  runbookRef: hello
  requestedBy: kevin
  params:
    who: Kevin
```

```console
$ kubectl get runs
NAME          RUNBOOK   PHASE       REASON   BY      AGE
hello-x7k2p   hello     Succeeded            kevin   12s

$ kubectl logs hello-x7k2p-mdptl
hello, Kevin
today I am happy
```

More in [`examples/`](examples/): a runbook that uses `kubectl` through its own
read-only service account, one that fails, one that times out, one that needs
approval, and a schedule, organized in folders.
[`examples/second-project.yaml`](examples/second-project.yaml) adds a second
project.

### Runbook fields

| Field | Description |
|---|---|
| `script` | Shell script, run with `sh -ec`. Set this or `command`. |
| `command` | Command and arguments, for runbooks with their own image. |
| `image` | Image to run. Defaults to the runner image (bash, kubectl, curl, jq). |
| `params` | Typed inputs: `string` (with optional `pattern`), `number`, `boolean`, `choice`, `secret`. They reach the container as `TF_PARAM_<NAME>`. A `choice` can list its choices from the cluster: see [Choices from the cluster](#choices-from-the-cluster). |
| `steps` | Run several scripts or commands in order instead of one: see [Steps](#steps). |
| `env` | Variables for every step: `{name, value}` or `{name, secret: {name, key}}` from a Secret of the namespace, masked in the logs. |
| `retries` | Runs a failed script again, up to this many times, with a growing wait. With steps, set it per step. |
| `serviceAccountName` | Account the pod runs as. Without one, no API token is mounted. |
| `timeoutSeconds` | Stops the run after this long. Default 600. |
| `historyLimit` | Finished runs kept. Default 20. |
| `folder` | Where it sits in the catalog, such as `database/backups`. Slashes nest folders. |
| `approval.required` | Hold each run until someone approves or rejects it. |
| `approval.approvers` | Users who may decide, besides admins. Nobody approves their own run. |
| `concurrency` | One run at a time: see [One run at a time](#one-run-at-a-time). |
| `notify` | List of `{channel, on}`: a channel from the config file and the events to send (`AwaitingApproval`, `Succeeded`, `Failed`). |

Every pod also gets `TF_RUN`, `TF_RUNBOOK` and `TF_STEP`.

### Choices from the cluster

A `choice` param can offer what exists instead of a fixed list. The form lists
the objects when it opens, as the runbook's `serviceAccountName` sees them, so a
runbook offers only what it may touch. `namespace` can use another param:

```yaml
params:
  - name: namespace
    type: choice
    choices: [apps, monitoring]
  - name: deployment
    type: choice
    choicesFrom:
      kubernetes:
        apiVersion: apps/v1
        resource: deployments
        namespace: $(params.namespace)
        # labelSelector: app.kubernetes.io/part-of=media
```

The server checks the value against the list again when the run starts, from
the UI, the API or a webhook. taskfleets needs `impersonate` on service
accounts for this; the runbook's account needs `list` on the resource.

### One run at a time

```yaml
concurrency:
  policy: Queue        # or Forbid; Allow is the default
  keyParams: [database]
```

With `Forbid` a run is refused while another of the runbook is going; the UI
says so before creating it. With `Queue` it waits, oldest first, and starts when
the others end. `keyParams` narrows the rule to runs with the same values of
those params, so restoring two different databases can still go side by side.
Runs waiting for approval do not hold the queue.

### Projects and folders

The catalog groups runbooks in two levels:

- **Projects are namespaces.** A namespace already holds a runbook's service
  account, its runs and its schedules, so it is also the project the catalog
  shows. Name and describe it with annotations, or the namespace name is used:

  ```yaml
  apiVersion: v1
  kind: Namespace
  metadata:
    name: platform
    annotations:
      taskfleets.com/project-name: Platform
      taskfleets.com/project-description: Shared databases and certificates.
  ```

- **Folders organize a project.** Set `folder` on a runbook, like
  `database/backups`; slashes make subfolders. Folders only change how the
  catalog looks, never who can run what.

Tags still filter across folders, for things like `postgres` or `read-only`.

### Git sync

A project can keep its runbooks in a GitHub repository instead of in the
cluster. Add one `GitSource` to the project's namespace:

```yaml
apiVersion: taskfleets.com/v1alpha1
kind: GitSource
metadata:
  name: runbooks
  namespace: platform
spec:
  url: https://github.com/acme/runbooks
  branch: main          # default main
  path: platform        # optional: only this directory
  intervalSeconds: 300  # default 300, at least 30
```

taskfleets reads every `.yaml` and `.yml` file under `path` and applies the
Runbooks, Schedules and Webhooks it finds to the namespace, with server-side apply.

- **Folders come from the repository.** `platform/database/backups/pg.yaml`
  shows under `database/backups`, unless the file sets `folder` itself.
- **Only Runbooks, Schedules and Webhooks**, and only in the GitSource's namespace. A
  file with anything else, or with another namespace, is skipped and shown
  as a problem in the UI. A repository cannot create a RoleBinding.
- **Deleting a file deletes its runbook.** A file that fails to parse keeps
  what it had: a typo does not delete anything.
- **Hand-made objects are left alone.** If a runbook with the same name
  already exists and did not come from Git, it is reported, not replaced.
- **Admins of the project** see the commit, the last sync, the problems and
  a *Sync now* button. `kubectl annotate gitsource runbooks
  taskfleets.com/sync-requested=$(date +%s)` does the same.

Public repositories need nothing else. Private ones, and editing from the UI,
need a GitHub App.

#### Editing from the UI

Admins of a folder can edit its runbooks in the UI, and create new ones:

- In a **synced project**, saving never touches the cluster. taskfleets opens
  a pull request on a `taskfleets/<user>/<runbook>-<time>` branch, with the
  user's name in it. The change goes live when someone merges it, at the next
  sync. Open pull requests are listed on the project.
- In a **project without Git**, saving changes the runbook right away.

Either way, the file is checked first like the sync would check it, then by
the API server with a dry run, so a broken runbook never gets to a pull
request.

#### The GitHub App

[Create a GitHub App](https://github.com/settings/apps/new) for your account
or organization:

1. No webhook (untick *Active*); taskfleets polls.
2. Repository permissions: **Contents: Read and write**, **Pull requests:
   Read and write**. Metadata: Read-only is added by GitHub. Read-only
   contents is enough if you only sync.
3. Create it, note the **App ID**, and generate a **private key**.
4. Install it on the repositories that hold runbooks.

Then add it to the config file:

```yaml
github:
  appID: 123456
  privateKey: |
    -----BEGIN RSA PRIVATE KEY-----
    ...
    -----END RSA PRIVATE KEY-----
```

Or keep the key in its own Secret, mounted as a file, with
`privateKeyFile: /etc/taskfleets-github/private-key.pem` instead of
`privateKey`. An App that can only read still syncs private repositories;
the UI then says it cannot open pull requests.

taskfleets asks GitHub for a token scoped to the one repository it needs,
for an hour at most. The key stays in the config secret; projects never hold
credentials.

> **Who can do what.** Anyone who can merge into the repository, or create a
> GitSource in a namespace, decides what runbooks there do, including which
> service account they run as. Protect the branch like you would protect the
> namespace.

### Approvals

```yaml
spec:
  approval:
    required: true
    approvers: [alice]
```

Runs of this runbook wait in `AwaitingApproval` and show up on the
**Approvals** page. An admin or a listed approver approves them, with an
optional comment, or rejects them, with a required one. Who decided, when and
why is kept in the run's `spec.approval`.

### Schedules

```yaml
apiVersion: taskfleets.com/v1alpha1
kind: Schedule
metadata:
  name: nightly-cleanup
spec:
  runbookRef: cleanup
  cron: "0 3 * * *"
  timeZone: America/Sao_Paulo
  params:
    dryRun: "false"
```

| Field | Description |
|---|---|
| `cron` | Five-field cron expression, or a shortcut such as `@hourly`. |
| `timeZone` | IANA name. Default UTC. |
| `params` | Values for each run. |
| `suspend` | Pauses the schedule. Admins can also pause and resume it in the UI. |
| `concurrencyPolicy` | `Forbid` (default) skips a run while the previous one is going; `Allow` starts it anyway. |
| `startingDeadlineSeconds` | How late a missed run may still start, for example after a restart. Default 300. |

Scheduled runs are started by `schedule/<name>`, and go through approval like
any other run.

### Steps

```yaml
spec:
  serviceAccountName: deployer
  steps:
    - name: build-tag
      script: |
        echo "image-tag=$(date +%Y%m%d)-$TF_PARAM_SERVICE" >> "$TF_OUTPUTS"
    - name: deploy
      retries: 2
      script: kubectl set image deploy/$TF_PARAM_SERVICE app=registry/app:$TF_OUT_BUILD_TAG_IMAGE_TAG
    - name: notify
      runbook: post-to-discord
      params:
        message: "deployed $(params.service) at $(steps.build-tag.outputs.image-tag)"
    - name: rollback
      when: OnFailure
      script: kubectl rollout undo deploy/$TF_PARAM_SERVICE
```

Each step runs in a pod of its own once the step before it ends, and has its
own logs; the run page shows each step and its logs apart.

| Field | Description |
|---|---|
| `script`, `command` | What the step runs, as for a runbook. |
| `runbook`, `params` | Runs another runbook of the namespace as a run of its own, with its rules and approval. Params can use `$(params.<name>)` and `$(steps.<step>.outputs.<key>)`. Runbooks call each other at most 3 levels deep. |
| `image`, `serviceAccountName`, `timeoutSeconds`, `env` | Override the runbook's, for this step. |
| `retries` | Runs a failed step again, up to this many times. |
| `when` | `OnSuccess` (default) runs it if no step before failed; `OnFailure` only if one did, for cleanup or rollback; `Always` either way. |
| `continueOnError` | A failure of this step does not fail the run or stop the next steps. |

A step hands values on by writing `key=value` lines to the file in
`$TF_OUTPUTS`. Later steps get them as `TF_OUT_<STEP>_<KEY>`, upper-cased with
dashes as underscores; the run shows them next to the step. Kubernetes keeps 4
KiB of them per step.

To start a runbook whose steps run other runbooks, a person must be allowed
to run those too.

### Secrets

```yaml
spec:
  params:
    - name: db-password
      type: secret
      required: true
  env:
    - name: API_KEY
      secret: {name: monitoring-creds, key: api-key}
```

A `secret` param shows as a password field. Its value goes to a Secret that
the run owns, so it goes away with the run, and never into the `Run` object;
the pod reads it with `secretKeyRef`. Runs with secret params cannot be run
again with the same values: start a new one. A secret param cannot have a
default, come from a schedule or a webhook, or be passed to another runbook.

Values of secret params and of `env` entries from Secrets are replaced by
`****` in the logs, even when split across writes. For that, each step's pod
gets the taskfleets binary from an init container that uses the controller's
own image; the controller finds it by reading its own pod. Set
`--tools-image` to use another image, or `--tools-image=none` to run steps
without masking and outputs.

### Webhooks

```yaml
apiVersion: taskfleets.com/v1alpha1
kind: Webhook
metadata:
  name: restart-on-alert
spec:
  runbookRef: restart-app
  # one run per firing alert in an Alertmanager notification
  forEach: '{.alerts[?(@.status=="firing")]}'
  params:
    - name: deployment
      from: "{.labels.deployment}"
    - name: namespace
      from: "{.labels.namespace}"
  tokenHash: sha256:4f1c...  # from the UI, or `taskfleets hash-token`
```

`POST /hooks/<namespace>/<name>` with `Authorization: Bearer <token>` (or
`?token=<token>` for callers that cannot set headers) starts runs. Params are
fixed `value`s or `from` a JSONPath into the JSON body, or into each item
with `forEach`, up to 10 runs per call. They are checked like any other run's,
so a caller can only send values the runbook accepts.

Only the token's SHA-256 is stored. An admin makes a token on the
**Webhooks** page; for webhooks synced from Git the page gives the hash to
commit. Without the UI:

```console
$ taskfleets hash-token --new
token: 3b1f...
hash:  sha256:9a0c...
```

With `concurrencyPolicy: Forbid`, the default, a call with the same params as
a run of this webhook that is still going starts nothing, so a repeated alert
does not pile up runs. `suspend: true` refuses calls. Runs are started by
`webhook:<name>` and go through approval like any other run.

For Alertmanager:

```yaml
receivers:
  - name: taskfleets
    webhook_configs:
      - url: https://taskfleets.example.com/hooks/ops/restart-on-alert
        http_config:
          authorization:
            credentials_file: /etc/alertmanager/secrets/taskfleets-token
```

## Web UI

The same binary serves the UI and its JSON API on `:8080`:

- **Runbooks**: the catalog, by project and folder, with search and tags.
- **Run form**: one field per parameter, checked as you type and again on the
  server, so a bad value never becomes a failed run.
- **Live logs**: lines stream from the pod as it runs.
- **History**: every run, who started it, how long it took and how it ended,
  with a button to run it again with the same values.
- **Approvals**: runs waiting for a decision, with their parameters.
- **Schedules**: when each runs next and how its last run went.
- **Cancel**: stop a run that is waiting or running.
- **Webhooks**: what calls each runbook, when it was last called, and its
  tokens. Admins create, edit, suspend and delete them; in Git projects a
  change opens a pull request, like runbooks.
- **Audit log**: who started, approved, cancelled or changed what, for admins
  of each project. The latest entries are kept in the ConfigMap
  `taskfleets-audit` of taskfleets' namespace; every entry is also in the
  controller's log.

### Logs after the pod is gone

Run logs come from the pods, which Kubernetes removes about a day after the
run. If a collector ships pod logs to [VictoriaLogs](https://docs.victoriametrics.com/victorialogs/),
as `victoria-logs-collector` does, point taskfleets at it and older runs keep
their logs:

```console
--log-archive-url=http://victoria-logs.monitoring:9428
```

The lines are the same as the pod printed, so secrets stay masked.

### API tokens

Everything the UI does goes through its JSON API, which also takes personal
tokens: make one under **API tokens** (the key in the sidebar) and send it as
`Authorization: Bearer tft_...`. A token acts as its owner, with their current
role, and stops working when they are removed from the config. A token cannot
make or delete tokens. Admins can delete anyone's.

```console
$ curl -H "Authorization: Bearer $TOKEN" -H 'Content-Type: application/json' \
    -d '{"params":{"service":"api"}}' \
    https://taskfleets.example.com/api/runbooks/ops/restart/runs
{"namespace":"ops","name":"restart-x7k2p"}
```

Only hashes are kept, in the Secret `taskfleets-tokens` of the namespace
taskfleets runs in, which its Role names and no other.

### Users and roles

| Role | Can |
|---|---|
| `none` | Nothing, unless a grant says otherwise. |
| `viewer` | See runbooks, runs, logs and schedules. |
| `operator` | Also start runs and cancel their own. |
| `admin` | Also approve or reject runs, cancel anyone's, pause schedules, edit and create runbooks, and sync from Git. |

Users and notification channels live in a config file, usually mounted from a
Secret and passed with `--config`:

```yaml
users:
  - name: alice
    role: admin
    passwordHash: "$2a$12$..."   # taskfleets hash-password
  - name: bob
    role: operator
    passwordHash: "$2a$12$..."
channels:
  ops:
    type: discord              # discord, slack or webhook
    url: https://discord.com/api/webhooks/...
externalURL: https://taskfleets.example.com   # for links in notifications
```

A user's `role` applies everywhere. **Grants** give users or groups another
role in a project (a namespace, or `*` for all) or in a folder of it:

```yaml
users:
  - name: nina
    role: none                  # sees nothing by default
    groups: [dba]
    passwordHash: "$2a$12$..."
grants:
  - project: platform
    folder: database            # this folder and the ones under it
    role: operator
    groups: [dba]
  - project: platform
    folder: database/backups
    role: admin                 # approves and pauses schedules here
    groups: [dba]
  - project: homelab
    folder: secrets
    role: none                  # takes the folder away from bob
    users: [bob]
```

The most specific grant wins: a named project beats `*`, and a deeper folder
beats a shallower one, so a grant can also remove access. Among grants that are
equally specific, the highest role wins. Runbooks, runs, approvals and
schedules a user cannot see are left out of every list, and opening them
directly answers as if they did not exist.

`taskfleets hash-password` reads a password (12 characters or more) and prints
its bcrypt hash. A `webhook` channel gets the event as JSON.

| Setting | Description |
|---|---|
| `--config` | The file above. Optional. |
| `TASKFLEETS_ADMIN_PASSWORD` | An extra admin account, named by `--admin-username` (default `admin`). Optional when the config file has users. |
| `TASKFLEETS_SESSION_KEY` | Signs session cookies. Random at each start if unset. |
| `--web-bind-address` | Default `:8080`; `0` turns the UI off. |

Every action people take (login, run, approve, reject, cancel, pause, edit,
sync) is
written to the log as an `audit` line, with the user and the outcome.

Sessions last 12 hours in an HttpOnly, SameSite=Strict cookie, and the UI
ships with a strict Content-Security-Policy. Put it behind TLS (an Ingress or
Gateway) before exposing it.

In demo mode (`--demo`) there is no login and nothing runs: runs are
simulated, with made-up logs, so the UI can be shown publicly.

## Metrics

With `--metrics-bind-address`, taskfleets exposes Prometheus metrics next to
the controller-runtime ones:

| Metric | Labels |
|---|---|
| `taskfleets_runs_finished_total` | namespace, runbook, phase, reason |
| `taskfleets_run_duration_seconds` | namespace, runbook, phase |
| `taskfleets_approval_wait_seconds` | namespace, runbook, approved |
| `taskfleets_schedule_runs_total` | namespace, schedule, outcome |
| `taskfleets_runs` (gauge, runs that exist now) | namespace, runbook, phase |

## Development

Requires Go, Node and access to a cluster. Tests need no cluster.

```sh
make test         # unit tests
make lint         # golangci-lint
make ui           # build the web UI into the binary
make dev-install  # apply the CRDs to the current cluster
TASKFLEETS_ADMIN_PASSWORD=... make dev-run   # run taskfleets locally against it
make ui-dev       # UI with hot reload on :5173, using the local taskfleets
```

Each commit on `main` whose tests pass gets its images published by the
Release workflow, as `ghcr.io/kevinfinalboss/taskfleets:sha-<commit>` and
`taskfleets-runner:sha-<commit>`, plus `latest`. To roll a running install to
the current commit, after updating its CRDs and RBAC:

```sh
make deploy-commit                 # or COMMIT=abc1234 for another one
```

It changes only the Deployment's image, so flags set on the install, such as
`--runner-image`, stay.

The UI is React, TypeScript, Vite and Tailwind in [`web/`](web/). It is
built into `internal/web/dist` and embedded in the Go binary, so taskfleets
stays a single binary with no Node at runtime.

## Roadmap

- Targets outside the cluster (AWS SSM, SSH)
- Helm chart

## License

[Apache-2.0](LICENSE)
