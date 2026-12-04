# Web UI

The tstorm workbench validates pasted `tstorm/v1` YAML, loads scenario templates, and runs workloads as Kubernetes Jobs or in the UI process. It displays run status, logs, and charts. The UI is embedded in the Go binary and has no separate build or database.

## Local preview

```sh
make build
./bin/tstorm serve ui --scenarios configs/examples
```

Open `http://127.0.0.1:8080`. Select a template or paste YAML, then click **Validate**.

## In-process runs

```sh
./bin/tstorm serve ui --local --scenarios configs/examples
```

Click **Run in process** to use the same generator as the [CLI](usage.md). This mode works on a laptop or in the UI pod without Kubernetes credentials or Prometheus. When `--local` and `--kubernetes` are both enabled, select **This process** or **Kubernetes** before validating or launching. In-process runs use one replica at the full scenario rate and leave process-wide Go runtime settings under operator control.

The UI runs one in-process scenario at a time and keeps the last ten runs, including their logs and charts, in memory. A restart clears that history. Shutdown cancels active generation and lets the runner drain. The charts sample load every five seconds and at completion. CPU shows a Go runtime estimate, and memory shows bytes managed by Go, excluding released heap memory. Both resource graphs cover the entire UI process. Generated stdout and structured diagnostics are visible in the selected run's log tail. Structured diagnostics also go to the server's stderr.

For a fresh Kubernetes install that runs exclusively in-process, use [the in-process overlay](../examples/k8s/ui-in-process) and apply `kubectl apply -k examples/k8s/ui-in-process` in the installation steps below. The overlay uses one UI replica and disables service-account token mounting. It omits the Job RBAC and runner service account. Size its CPU and memory requests and limits for the UI and generator together.

## Kubernetes

### Helm

Use the [README installation commands](../README.md#kubernetes-setup) to install the [example chart](../examples/k8s/charts/tstorm-ui) in a dedicated namespace. Use one Jobs-enabled workbench per namespace because runners use the `tstorm-runner` service account and the UI lists Jobs in its namespace.

| Value | Behavior |
| --- | --- |
| `image`, `runnerImage` | Full image references. The runner defaults to the UI image. |
| `auth.existingSecret`, `auth.tokenKey` | Name and key of the access token Secret. Defaults to `tstorm-ui` and `token`. |
| `mode` | `kubernetes` launches Jobs, `in-process` runs within the UI pod without Job RBAC, and `both` offers a choice in the UI. |
| `zones`, `nodeWorkload` | Node zone labels and an optional workload selector with a matching `NoSchedule` toleration. |
| `scenarioConfigMap`, `allowedEndpoints` | An optional ConfigMap of scenario YAML files and a list of exact exporter endpoints. The default smoke scenario uses discard. |
| `prometheus.url`, `prometheus.existingSecret` | Prometheus API URL and optional bearer token Secret. The token defaults to the `token` key. |
| `prometheus.podMonitor.enabled` | Creates a PodMonitor for Job runners. Enable it when the cluster has the Prometheus Operator CRD and configure `prometheus.podMonitor.labels` if needed for discovery. |

For zonal Jobs and in-process runs in the same UI, customize the node labels in [values-zonal.yaml](../examples/k8s/charts/tstorm-ui/values-zonal.yaml), then install with those values.

```sh
helm upgrade --install tstorm-ui ./examples/k8s/charts/tstorm-ui \
  --namespace tstorm-load --set-string image="$TSTORM_IMAGE" \
  -f examples/k8s/charts/tstorm-ui/values-zonal.yaml --wait
```

### Plain manifests

The [example manifests](../examples/k8s/ui) include a namespace, service accounts, namespaced RBAC, ConfigMaps, a resource quota, a Deployment, and a ClusterIP Service. The UI service account can create and read Jobs, delete Jobs during cleanup of a partially submitted zonal run, list pods, and read pod logs in `tstorm-load`. Runner pods use a separate service account with token mounting disabled.

1. Publish the tstorm image and replace both `tstorm:ui-example` values in `deployment.yaml` with that image. Set the Prometheus URL in the Deployment or remove the `--prometheus` flag and its value to deploy without charts.
2. Keep the example's empty exporter allowlist for a smoke run with the discard exporter. To enable network exporters, set `allowed-endpoints` in the `tstorm-ui-settings` ConfigMap to a comma-separated list of exact exporter endpoints. Templates go in the `tstorm-ui-scenarios` ConfigMap as lowercase DNS-label names ending in `.yaml`. The catalog reads the mounted directory at request time. Kubernetes mode lists mounted templates only. The built-in `example` is available in preview mode. For dedicated runner nodes, `--node-workload` sets the `workload` node selector and matching `NoSchedule` toleration. Restart the Deployment after changing settings passed as environment variables.
3. Generate an access token, create the Secret, and deploy. Keep the token for the UI's **Access token** field.

```sh
kubectl apply -f examples/k8s/ui/namespace.yaml
TSTORM_UI_ACCESS_TOKEN="$(openssl rand -hex 32)"
kubectl -n tstorm-load create secret generic tstorm-ui --from-literal=token="$TSTORM_UI_ACCESS_TOKEN"
kubectl apply -k examples/k8s/ui
kubectl -n tstorm-load rollout status deploy/tstorm-ui
kubectl -n tstorm-load port-forward svc/tstorm-ui 8080:8080
```

Open `http://127.0.0.1:8080`, enter the token and select **Connect**. The manifest includes `traces` for constant load, `traces-spike` for bursts, and `traces-pyramid` for a ramp up and down. Load a template, validate it, and select **Launch Job**. To run multiple tracing replicas, set `runtime.trace_replicas` to a number from 2 to 5 in a single trace pipeline scenario. The runtime divides the configured trace rate across the requested replicas. For shared access use HTTPS and restrict network access to the workbench. If Prometheus requires a bearer token, inject `TSTORM_UI_PROMETHEUS_TOKEN` from a Secret.

### Zonal Jobs

Set `zones` in `tstorm-ui-settings` to a comma-separated list such as `PA2,ME1,GZ1` and restart the UI Deployment. On the command line the equivalent setting is `--kubernetes --zones PA2,ME1,GZ1`. The zone values must match the nodes' `topology.kubernetes.io/zone` labels exactly, including case.

The UI creates one Job with one pod for each zone. Job names include the shared run ID, lowercase zone, and 1-based position in the configured list, such as `tstorm-z-abcde234567a-pa2-1` and `tstorm-z-abcde234567a-me1-2`. Each Job has a required node selector for its zone. The UI groups the Jobs into one run and shows the runner pods in the log selector. Zones with no eligible node stay pending until the Job deadline.

Zonal runs accept a single trace pipeline. Leave `runtime.trace_replicas` unset or set it to the zone count. tstorm divides the scenario's total rate and optional minimum-generated-rate check across all configured zones. With 3000 traces/s and three zones, each Job targets 1000 traces/s. Leave `zones` empty to use one Kubernetes Job per run.

## Logs and charts

- **Logs** shows up to 200 lines or 64 KiB of output from the selected Kubernetes runner pod. Select a pod to inspect an individual replica.
- **Load** shows scheduled, generated, and dropped records per second, summed across the run's pods. Select the signal to use samples/s, logs/s, or traces/s as appropriate.
- **CPU** shows cores used by the runner containers and **Memory** shows their combined working set in MiB. Charts query the last 30 minutes at 15-second steps and use a one-minute rate window for counters.

Prometheus must scrape runner pods on the named `metrics` port (9090). When using Prometheus Operator, apply [podmonitor.yaml](../examples/k8s/ui/podmonitor.yaml) separately and ensure the Prometheus instance selects it. Preserve the `namespace` and `pod` labels on tstorm metrics and scrape the kubelet cAdvisor endpoint for CPU and memory series with `namespace`, `pod`, and `container="generator"` labels. Short jobs may finish before enough samples are collected for a rate.

## Limits and shutdown

The UI writes no run history or edited files to disk. A Kubernetes scenario is serialized into each Job specification. Anyone with access to that Job can read it. Put only shareable scenario data in the editor and mounted catalog. The UI rejects exporter authentication, TLS overrides that load files or skip verification, and network destinations outside the configured allowlist. It limits each scenario to 48 KiB, 30 minutes, eight pipelines, and 32 workers per pipeline. Configure namespace quotas to bound total concurrent usage.

Jobs expire one hour after reaching a terminal state. Logs are available while their pods remain available in Kubernetes. Scaling down the UI leaves existing Jobs under Kubernetes control.

```sh
kubectl -n tstorm-load scale deploy/tstorm-ui --replicas=0
```

The UI is opt-in. The other CLI commands run without a UI listener.
