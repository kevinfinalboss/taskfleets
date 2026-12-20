# taskfleets

Lightweight, Kubernetes-native runbooks. Define an operational task once, with
typed parameters, and run it on demand in its own pod, with its own
permissions.

> **Status: early development.** The controller and the web UI work;
> approvals and schedules are next. APIs may change.

## Why

Tools like Rundeck solve "let people run ops tasks safely", but they bring a
JVM, a database and their own idea of hosts and permissions. taskfleets keeps
everything in Kubernetes:

- **Runbooks are CRDs.** Keep them in Git, review them like code.
- **Every run is a pod.** Isolated, with logs, a timeout and no retries.
- **Least privilege per runbook.** Each runbook names its own service account;
  without one, its pod gets no API access at all.
- **No database.** State lives in `Runbook` and `Run` objects.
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
               Run status: Pending → Running → Succeeded / Failed
```

A run fails before starting when its parameters are invalid or its runbook does
not exist, and the message lists every problem at once. Finished runs beyond the
runbook's `historyLimit` are deleted, oldest first.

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
read-only service account, one that fails, and one that times out.

### Runbook fields

| Field | Description |
|---|---|
| `script` | Shell script, run with `sh -ec`. Set this or `command`. |
| `command` | Command and arguments, for runbooks with their own image. |
| `image` | Image to run. Defaults to the runner image (bash, kubectl, curl, jq). |
| `params` | Typed inputs: `string` (with optional `pattern`), `number`, `boolean`, `choice`. They reach the container as `TF_PARAM_<NAME>`. |
| `serviceAccountName` | Account the pod runs as. Without one, no API token is mounted. |
| `timeoutSeconds` | Stops the run after this long. Default 600. |
| `historyLimit` | Finished runs kept. Default 20. |

Every pod also gets `TF_RUN` and `TF_RUNBOOK`.

## Web UI

The same binary serves the UI and its JSON API on `:8080`:

- **Runbooks**: the catalog, with search and tags.
- **Run form**: one field per parameter, checked as you type and again on the
  server, so a bad value never becomes a failed run.
- **Live logs**: lines stream from the pod as it runs.
- **History**: every run, who started it, how long it took and how it ended,
  with a button to run it again with the same values.

There is one admin account for now. Set its password, and a session key so
logins survive restarts:

| Setting | Description |
|---|---|
| `TASKFLEETS_ADMIN_PASSWORD` | Required, unless `--demo`. |
| `TASKFLEETS_SESSION_KEY` | Signs session cookies. Random at each start if unset. |
| `--admin-username` | Default `admin`. |
| `--web-bind-address` | Default `:8080`; `0` turns the UI off. |

Sessions last 12 hours in an HttpOnly, SameSite=Strict cookie, and the UI
ships with a strict Content-Security-Policy. Put it behind TLS (an Ingress or
Gateway) before exposing it.

In demo mode (`--demo`) there is no login and nothing runs: runs are
simulated, with made-up logs, so the UI can be shown publicly.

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

The UI is React, TypeScript, Vite and Tailwind in [`web/`](web/). It is
built into `internal/web/dist` and embedded in the Go binary, so taskfleets
stays a single binary with no Node at runtime.

## Roadmap

- Approvals and notifications (webhooks, Discord)
- Schedules
- Git sync: pull runbooks from a repository, and turn UI edits into pull requests
- Targets outside the cluster (AWS SSM, SSH)
- Helm chart

## License

[Apache-2.0](LICENSE)
