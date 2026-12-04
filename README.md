<img src="docs/assets/tstorm-icon.png" alt="tstorm pixel tornado" width="384">

# tstorm

A Go load generator for observability pipelines. Generate synthetic metrics, logs, and traces with bounded concurrency, configurable load profiles, and Prometheus self-metrics.

## Quick start

```sh
make build
./bin/tstorm run logs --config configs/examples/logs.yaml --duration 1s --rate 1000
```

This sends synthetic logs to a local discard sink and reports the result on stderr.

## Web UI

```sh
make build
./bin/tstorm serve ui --local --scenarios configs/examples
```

Open `http://127.0.0.1:8080` to select or paste a YAML scenario, validate it, and run it inside the UI process. The workbench shows run status, logs, and load and resource charts. [Web UI guide](docs/ui.md)

## Kubernetes setup

Install the example Helm chart with a tstorm image your cluster can pull. The default mode launches Kubernetes Jobs from the UI.

```sh
TSTORM_IMAGE=registry.example.com/tstorm:your-tag
kubectl create namespace tstorm-load
TSTORM_UI_ACCESS_TOKEN="$(openssl rand -hex 32)"
kubectl -n tstorm-load create secret generic tstorm-ui --from-literal=token="$TSTORM_UI_ACCESS_TOKEN"
helm upgrade --install tstorm-ui ./examples/k8s/charts/tstorm-ui \
  --namespace tstorm-load --set-string image="$TSTORM_IMAGE" --wait
kubectl -n tstorm-load port-forward svc/tstorm-ui 8080:8080
```

Open `http://127.0.0.1:8080`, connect with the token, and select the bundled `traces` scenario. Set `mode=in-process` to run inside the UI pod or use the zonal values example to enable both modes and launch one Job per zone. [Helm chart](examples/k8s/charts/tstorm-ui) · [Zonal values](examples/k8s/charts/tstorm-ui/values-zonal.yaml) · [Plain Kubernetes manifests](examples/k8s/ui)

## Scenario as code

Save this as `scenario.yaml`. It schedules JSON logs at 1,000 records/s for five seconds and bounds the queue by item count and bytes.

```yaml
apiVersion: tstorm/v1
kind: Scenario
metadata:
  name: local-log-load
runtime:
  duration: 5s
  seed: 42
  workers: 4
profiles:
  steady: {type: constant, rate: 1000}
generators:
  logs:
    type: synthetic
    styles:
      - {name: json, weight: 1}
exporters:
  discard: {type: discard}
pipelines:
  - name: logs
    signal: logs
    generator: logs
    profile: steady
    rate_unit: records_per_second
    batch: {max_items: 100, max_bytes: 64KiB, flush_interval: 100ms}
    queue: {capacity: 1000, max_bytes: 1MiB, policy: drop_newest}
    exporters: [discard]
```

## Run examples

These commands use discard exporters. They can run locally without a backend.

```sh
# Validate and render the scenario before opening exporters.
./bin/tstorm run logs --config scenario.yaml --dry-run

# Override the log rate, duration, seed, and worker count.
./bin/tstorm run logs --config scenario.yaml --rate 1500 --duration 2s --seed 7 --workers 2

# Generate 1,000 metric samples per second.
./bin/tstorm run metrics --config configs/examples/metrics.yaml --rate 1000 --duration 2s

# Generate 5,000 traces per second and bound the shutdown drain.
./bin/tstorm run traces --config configs/examples/traces.yaml --rate 5000 --duration 2s --workers 8 --shutdown-timeout 3s

# Run independent metrics, logs, and traces pipelines with JSON diagnostics.
./bin/tstorm run mixed --config configs/examples/mixed.yaml --duration 2s --log-format json

# Enable debug diagnostics and hide the startup artwork.
./bin/tstorm run logs --config scenario.yaml --duration 1s --log-level debug --no-banner
```

Set `--no-banner` or `TSTORM_NO_BANNER=1` to hide the ASCII mascot. It is also hidden for JSON logs and redirected stderr.

## Benchmarks

```sh
# Measure configured pipeline throughput with discard exporters.
./bin/tstorm benchmark pipeline --config configs/examples/mixed.yaml --duration 2s

# Measure string generation, worker scheduling, and allocations.
make bench BENCH='Benchmark(LogStrings|FixedWorkers)$' BENCH_COUNT=3

# Measure HTTP and gRPC exporters against loopback receivers.
make bench BENCH_TAGS=integration BENCH='Benchmark(HTTPExporter|GRPCExporter)$' BENCH_COUNT=3
```

Make writes benchmark results to `bin/test-results/bench.txt`. [More benchmarks, profiles, and measured results](docs/performance.md).

## Documentation

- [Web UI and Kubernetes integration](docs/ui.md)
- [Trace load testing and Kubernetes](docs/trace-load.md)
- [Local sandbox and CLI usage](docs/usage.md)
- [Protocol compatibility](docs/protocols.md)
- [Extension guide](docs/extensions.md)
- [Go load generator best practices](docs/best-practices/0001-golang-best-practices.md)
