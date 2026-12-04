# Load testing trace storage

1. Choose an OTLP endpoint and verify a short run by reading a trace back from storage.
2. Choose a profile and replica count. By default, open-loop rates apply per replica. For 5,000 traces/s, run five replicas at 1,000 each or one process with `--rate 5000`.
3. Check scheduled and generated traces, accepted spans, missed work, and export attempts. Measure OTLP requests/s and drain time separately.
4. Use closed-loop mode with a fixed worker count when comparing receiver latency.

## Endpoints

| Backend | OTLP HTTP from the host | OTLP gRPC from the host |
| --- | --- | --- |
| Tempo 2.x / 3.x | `http://127.0.0.1:14318/v1/traces` | `127.0.0.1:14317` |
| VictoriaTraces | `http://127.0.0.1:10428/insert/opentelemetry/v1/traces` | The example uses HTTP |

In Kubernetes, use the OTLP receiver service address, such as a Tempo distributor or an OTLP gateway. For gRPC, set `type: otlp_grpc` and `endpoint: host:port`. Local plaintext gRPC requires `tls: {enabled: false}`. TLS uses system roots or the root specified by `tls.ca_file`. Use `auth.token_env` to read a bearer token from the environment. [Tempo configuration](https://grafana.com/docs/tempo/latest/configuration/)

## Profiles

| File in `configs/examples/trace-load` | Workload |
| --- | --- |
| `constant.yaml` | 1,000 traces/s per replica for one minute |
| `requests.yaml` | 1,000 traces/s per replica, with one trace per OTLP request |
| `spike.yaml` | 200 traces/s per replica, spiking to 1,000 for three seconds every 15 seconds |
| `pyramid.yaml` | Per replica, a linear ramp from 200 to 1,000 over 30 seconds, then back to 200 over 30 seconds |
| `closed-loop.yaml` | 16 workers per replica, one trace per OTLP request, with each worker waiting for completion before starting the next |
| `production.yaml` | 5,000 traces/s shared across five replicas, with result thresholds and progress logs |

In closed-loop mode, `--workers` controls concurrency like `hey -c`. Set `transport.max_in_flight` at least as high as the worker count. Requests share a long-lived HTTP transport or gRPC channel. With `batch.max_items: 1`, each successful request carries one trace. Closed-loop load is bounded by concurrency and duration. Use open-loop to target a fixed trace rate.

## Local run

```sh
make build sandbox-tempo-up
make test-tempo
export TSTORM_TRACE_ENDPOINT=http://127.0.0.1:14318/v1/traces
export TSTORM_TRACE_NAMESPACE="$(uuidgen)"
./bin/tstorm run traces --config configs/examples/trace-load/constant.yaml --duration 10s --rate 5000
make sandbox-tempo-down
```

Set `TSTORM_TEMPO_IMAGE_TAG=2.10.5` before starting the sandbox to use Tempo 2. For VictoriaTraces, use `make sandbox-victoriatraces-up`, `make test-victoriatraces`, and the URL in the endpoint table.

## Kubernetes Job

Build the image from the root Dockerfile and make it available to the test cluster. Set an immutable tag or digest in the [Job manifest](../deployments/k8s/trace-load-job.yaml). Create the ConfigMap and Job in the intended test namespace.

```sh
kubectl -n loadtest create configmap tstorm-traces \
  --from-file=scenario.yaml=configs/examples/trace-load/production.yaml \
  --from-literal=endpoint=http://tempo-distributor.tracing.svc:4318/v1/traces
kubectl -n loadtest create -f deployments/k8s/trace-load-job.yaml
kubectl -n loadtest logs -l job-name=tstorm-traces --prefix --max-log-requests=5
kubectl -n loadtest wait --for=condition=complete job/tstorm-traces --timeout=180s
```

The Job starts five pods with the same profile. The Downward API exposes a pod UID to keep each pod's trace IDs distinct. Pods start independently, so spikes can be offset by the difference in startup times. Give a new run a new Job name and use a separate ConfigMap if its settings differ from an active run.

The container writes JSON Lines to stderr. The startup event includes the scenario, instance, profile, mode, and worker count. The final event includes the outcome, generated traces/s, export attempts/s, and delivery counts in spans. The admin endpoints are available on port 9090 inside the pod.

### Result thresholds and metrics

`production.yaml` divides its 5,000 traces/s target across `runtime.trace_replicas: 5`. Keep that value aligned with the Job's `parallelism` and `completions`. In this configuration, `--rate` overrides the aggregate target. The minimum result threshold applies to each pod.

The runner checks `runtime.trace_checks` after draining. The example requires at least 950 generated traces/s per pod and allows at most 1% dropped traces and 1% unconfirmed spans. Omit a threshold to disable it, or set it to zero for zero tolerance. A failed check produces a nonzero exit code and a reason on stderr. The scheduler emits JSON progress every five seconds. Use `run_id` to group logs from one Job and `instance` to distinguish pods.

If the cluster runs Prometheus Operator, apply the [PodMonitor](../deployments/k8s/trace-load-podmonitor.yaml) in the same namespace and ensure your Prometheus selects it. It scrapes `/metrics` from each pod's `admin` port.

`tstorm_otlp_slot_wait_seconds` measures time waiting for a transport slot. `tstorm_otlp_response_seconds` measures the exchange after slot acquisition, including the HTTP response read or the gRPC call. Metrics use the configured exporter name and protocol as labels and count retries separately. The `tstorm sandbox` Grafana dashboard shows p50/p95/p99, in-flight requests, status codes, timeouts, and slot acquisition failures. Storage panels use native Tempo and VictoriaTraces counters plus process CPU and RSS.

For a 15–30-minute Kubernetes soak, update the scenario duration and allow for startup and drain time in the Job's `activeDeadlineSeconds`. Set `batch.max_items: 1` for the OTLP requests/s workload. Compare all five pods, then repeat with a slow receiver and send SIGTERM to one pod in the test namespace.

### Local soak

Set `TSTORM_TRACE_ENDPOINT` and run `make trace-soak-local` to launch five local processes. The default is 15 minutes with batching. Set `TSTORM_TRACE_SOAK_MODE=requests` for one trace per request or `TSTORM_TRACE_SOAK_DURATION=20s` for a smoke run. The runner saves JSONL from each replica and an aggregate summary in a temporary directory. The Make target fails if any process fails.

## Verified results

The following runs used an Apple M4 Pro, Docker Desktop, and 4–8 spans per trace. End-to-end tests read traces back from Tempo 2.10.5 and 3.1.1 after export over HTTP and gRPC, and from VictoriaTraces 0.13.0 after export over HTTP.

| Scenario | Traces in 10 seconds | OTLP requests/s | Missed traces / rejected spans |
| --- | ---: | ---: | ---: |
| Tempo 3.1.1, batched, one process | 50,000 | ~100 | 0 / 0 |
| VictoriaTraces 0.13.0, batched, one process | 50,000 | ~100 | 0 / 0 |
| Tempo 3.1.1, one trace per request | 50,000 | ~4,983 | 0 / 0 |
| Tempo 3.1.1, batched, five local processes | 50,000 total | ~496 | 0 / 0 |

Reported rates include drain time. Five local processes also passed the production thresholds in both 20-second smoke runs against Tempo 3.1.1. Each scheduled and generated 100,000 traces in aggregate. The batched run made 9,992 OTLP attempts and the unbatched run made 100,000. Both had zero unconfirmed spans.

The Kubernetes Job passed a client dry run. A five-pod soak and PodMonitor discovery remain to be verified on the target cluster.
