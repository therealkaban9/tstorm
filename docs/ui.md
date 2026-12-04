# Web UI

The tstorm workbench validates pasted `tstorm/v1` YAML, loads scenario templates, and launches Kubernetes Jobs. It displays Job status, JSON logs for each runner pod, and charts for the selected run. The UI is embedded in the Go binary and has no separate build or database.

## Local preview

```sh
make build
./bin/tstorm serve ui --scenarios configs/examples
```

Open `http://127.0.0.1:8080`. Select a template or paste YAML, then click **Validate**. Local preview supports editing and validation. **Launch Job** becomes available in Kubernetes mode. For local generation, use the [CLI](usage.md).

## Kubernetes

The [example manifests](../examples/k8s/ui) include a namespace, service accounts, namespaced RBAC, ConfigMaps, a resource quota, a Deployment, and a ClusterIP Service. The UI service account can create and read Jobs, list pods, and read pod logs in `tstorm-load`. Runner pods use a separate service account with token mounting disabled.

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

## Logs and charts

- **Pod logs** shows up to 200 lines or 64 KiB of output from the selected runner pod. Select a pod to inspect an individual replica.
- **Load** shows scheduled, generated, and dropped records per second, summed across the run's pods. Select the signal to use samples/s, logs/s, or traces/s as appropriate.
- **CPU** shows cores used by the runner containers and **Memory** shows their combined working set in MiB. Charts query the last 30 minutes at 15-second steps and use a one-minute rate window for counters.

Prometheus must scrape runner pods on the named `metrics` port (9090). When using Prometheus Operator, apply [podmonitor.yaml](../examples/k8s/ui/podmonitor.yaml) separately and ensure the Prometheus instance selects it. Preserve the `namespace` and `pod` labels on tstorm metrics and scrape the kubelet cAdvisor endpoint for CPU and memory series with `namespace`, `pod`, and `container="generator"` labels. Short jobs may finish before enough samples are collected for a rate.

## Limits and shutdown

The UI stores no run history or edited files. A launched scenario is serialized into the Kubernetes Job specification. Anyone with access to that Job can read it. Put only shareable scenario data in the editor and mounted catalog. The UI rejects exporter authentication, TLS overrides that load files or skip verification, and network destinations outside the configured allowlist. It limits each scenario to 48 KiB, 30 minutes, eight pipelines, and 32 workers per pipeline. Configure namespace quotas to bound total concurrent usage.

Jobs expire one hour after reaching a terminal state. Logs are available while their pods remain available in Kubernetes. Scaling down the UI leaves existing Jobs under Kubernetes control.

```sh
kubectl -n tstorm-load scale deploy/tstorm-ui --replicas=0
```

The UI is opt-in. The other CLI commands run without a UI listener.
