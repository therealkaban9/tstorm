# CLI and local sandbox

## Build and configure

The Go toolchain is pinned in `go.mod`.

```sh
make build
./bin/tstorm version
./bin/tstorm config init > local.yaml
./bin/tstorm config validate --config local.yaml
./bin/tstorm config render --config local.yaml
./bin/tstorm inspect cardinality --config local.yaml
```

Settings resolve in this order: explicit flags, `TSTORM_*` environment variables, YAML, then defaults. YAML can reference environment variables with `${NAME}`. Set exporter credentials through `auth.token_env`. `config render` redacts resolved tokens and endpoint query parameters. YAML anchors are supported within loader limits. Merge keys are unsupported. Run `make schema` to regenerate the [JSON Schema](../schemas/config.v1.schema.json).

## Read load

Use [`tstorm read`](read-load.md) to query metrics, logs and traces at a target HTTP requests per second.

## Logs

```sh
./bin/tstorm list log-styles
./bin/tstorm run logs --config configs/examples/logs.yaml --duration 1s --rate 1000
```

The example uses a discard sink. Use `type: stdout` for NDJSON on stdout or `type: file` and `path` to write to a file. `run logs` runs one pipeline with one exporter. Set style weights under `generators.<name>.styles`. Multiline messages stay in one NDJSON record. The final JSON report goes to stderr. Use `--dry-run` to validate and render the scenario before opening the exporter.

On SIGINT or SIGTERM, the CLI stops scheduling, drains queued work within `runtime.shutdown_timeout`, writes its final report, and exits with status 130. Run `make test-e2e` to exercise shutdown.

To save the final report for a local log run, set `report: {enabled: true, interval: 1s, output: ./report.json}`. The report includes target and achieved rates, queue high-water marks, export latency percentiles, peak memory, and the exit reason.

### Message size

For the `json` style, configure weighted severity and body size on the generator.

```yaml
severity: {debug: 10, info: 70, warn: 15, error: 4, fatal: 1}
message_size: {distribution: lognormal, min_bytes: 128, max_bytes: 4096, mean_bytes: 1024}
```

Sizes refer to the UTF-8 message body before JSON or OTLP encoding. Use equal bounds for `constant`, both bounds for `uniform`, and a mean or median for `lognormal`. The lognormal parameters describe the underlying distribution before rounding and clamping.

### Closed-loop logs

```sh
./bin/tstorm run logs --config configs/examples/logs-closed-loop.yaml
```

In `closed_loop` mode, each worker gets one batch at a time. The scheduler issues the next batch after the worker finishes the previous one. `batch.max_items` sets the job size, and `batch.max_bytes` can split it into multiple requests. Reserve queue space for one full batch per worker. The report shows records/s in `generated_rate` and export attempts/s in `export_attempt_rate`. The example uses local VictoriaLogs.

### VictoriaLogs and syslog

```sh
make sandbox-victorialogs-up
make test-victorialogs
./bin/tstorm run logs --config configs/examples/logs-victorialogs.yaml --duration 5s
make sandbox-victorialogs-down
```

The VictoriaLogs exporter supports gzip and uses `service` as a stream field. Its test queries JSON, Nginx, and multiline Python and Java events.

```sh
./bin/tstorm run logs --config configs/examples/logs-syslog-tcp.yaml --duration 5s
```

The syslog example expects a local receiver at `127.0.0.1:1514`. TCP uses octet-counted frames. Connections can carry multiple batches and are bounded by the worker count and `transport.max_in_flight`. A successful socket write is recorded as `unknown` because plain syslog has no application acknowledgment. [RFC 6587](https://www.rfc-editor.org/rfc/rfc6587.html)

For UDP, set `type: syslog_udp` and the receiver address. Each datagram carries one message and is limited to 480 bytes for IPv4 interoperability. [RFC 5426](https://www.rfc-editor.org/rfc/rfc5426.html)

## Metrics

### Prometheus and OpenMetrics

```sh
./bin/tstorm serve prometheus --config configs/examples/scrape.yaml
curl -fsS http://127.0.0.1:9091/metrics
```

The fixed catalog supports counters, gauges, classic histograms, and summaries. `metric_types` weights distribute logical series. One histogram or summary update publishes the related group of series. The load profile controls updates at the `--refresh` interval, independently of scrape frequency. The request's `Accept` header selects Prometheus Text 0.0.4 or OpenMetrics 1.0.

A generator can use label domains such as `labels: {node: {cardinality: 5}, zone: {cardinality: 2}}`. This supplies up to ten unique combinations per metric family and replaces the default `series` label. Validation fails if the domains cannot represent the configured series count.

For pull and file snapshots, `cardinality.churn_per_second` replaces series in order, updating the `generation` label and resetting cumulative state. Each snapshot contains only active series. Replacements between snapshots are coalesced into the latest generation.

For file snapshots, configure `type: file`, `path`, and `encoding: prometheus_text` or `encoding: openmetrics_text`. `serve prometheus` atomically updates the file at the refresh interval and skips the HTTP listener.

```sh
make sandbox-prometheus-up
make test-prometheus
make sandbox-prometheus-down
```

The sandbox serves the synthetic endpoint on port 9091 and Prometheus on port 9092. It scrapes both text formats and verifies stored series through PromQL. For custom ports, set `TSTORM_SCRAPE_PORT`, `TSTORM_PROMETHEUS_PORT`, and `TSTORM_PROMETHEUS_URL` for the query test.

### Remote Write

```sh
make sandbox-victoriametrics-up
make test-victoriametrics
./bin/tstorm run metrics --config configs/examples/remote-write.yaml
make sandbox-victoriametrics-down
```

The fixture writes counters, gauges, and classic histograms through Remote Write 1.0 and queries VictoriaMetrics to verify storage. The CLI writes counters and gauges using one worker. VictoriaMetrics listens on `127.0.0.1:8428` by default. Successful HTTP exchanges are counted as `unknown_samples` because Remote Write 1.0 does not acknowledge individual records. [Remote Write 1.0 specification](https://prometheus.io/docs/specs/prw/remote_write_spec/)

## Traces and mixed workloads

See the [trace load guide](trace-load.md) for Tempo and VictoriaTraces endpoints, workload profiles, and Kubernetes examples. The trace generator supports `events: {min_count: 0, max_count: 4}` to add up to four events per span. With `links: {probability: 0.05}`, selected spans link to the root of the previous synthetic trace. The first trace has no links.

```sh
./bin/tstorm run mixed --config configs/examples/mixed.yaml --duration 1s
```

Metrics, logs, and traces run independently under a shared queue budget. The stderr summary reports each pipeline. Shared-budget policies include `drop_newest`, `drop_oldest`, and `fail`.

```sh
make sandbox-collector-up
make test-collector
./bin/tstorm run mixed --config configs/examples/mixed-collector.yaml
make sandbox-collector-down
```

Collector listens on 4318 for OTLP HTTP and 4317 for OTLP gRPC. The test queries metrics in VictoriaMetrics, logs in VictoriaLogs, and traces by ID in Tempo and VictoriaTraces. Tempo's direct host OTLP ports are 14318 and 14317.

## Full sandbox

The sandbox requires Docker Engine and Docker Compose.

```sh
make sandbox-up
make sandbox-status
docker compose --profile core --profile loadgen up -d --build tstorm-loadgen
make test-collector
make sandbox-down
```

`make sandbox-up` waits for local endpoints. Rerun the readiness check with `make sandbox-wait` or adjust `TSTORM_SANDBOX_READY_TIMEOUT` in seconds.

Open Grafana at `http://127.0.0.1:3000` in Viewer mode. The `tstorm sandbox` dashboard reads generator metrics from the local Prometheus. The load generator container emits all three signals for two minutes. Set the dashboard time range to include the run after the container stops.

Run host-side examples with `make demo-metrics`, `make demo-logs`, `make demo-traces`, or `make demo-mixed`. View container logs with `make sandbox-logs`. Use `make sandbox-down` to preserve data or `make sandbox-reset` to remove the sandbox volumes and their data.

### Network faults

```sh
make sandbox-faults-up
make test-faults
make sandbox-faults-down
```

The profile places Toxiproxy in front of VictoriaLogs. The test adds response delay and TCP resets, checks retry limits, and removes its rules afterward. Use separate Compose projects for concurrent runs. [Toxiproxy documentation](https://github.com/Shopify/toxiproxy)

## Inspection and benchmarks

```sh
./bin/tstorm list exporters
./bin/tstorm list span-providers
./bin/tstorm inspect payload --config configs/examples/logs.yaml --count 3
./bin/tstorm benchmark pipeline --config configs/examples/mixed.yaml --duration 1s
```

The pipeline benchmark uses the selected load profile with discard exporters. Run `make check test-race test-cover` for development checks, `make fuzz` to run discovered fuzz tests, and `make test-integration test-e2e` for tagged suites. Microbenchmarks are available through `make bench`. See [benchmark commands and results](performance.md).

## Compare terminal artwork

Clone the upstream tools into the ignored `opensouces-repos` directory:

```sh
mkdir -p opensouces-repos
git clone https://github.com/TheZoraiz/ascii-image-converter.git opensouces-repos/ascii-image-converter
git clone https://github.com/hpjansson/chafa.git opensouces-repos/chafa
```

Install Chafa with your package manager, for example `brew install chafa` on macOS, or build the local checkout using its upstream instructions. The script builds ascii-image-converter from its checkout and prefers a locally built Chafa when present. Override either binary with `ASCII_IMAGE_CONVERTER_BIN` or `CHAFA_BIN`.

```sh
./scripts/render-banner-examples.sh
cat bin/banner-examples/converter-detailed.txt
cat bin/banner-examples/chafa-ascii.txt
cat bin/banner-examples/chafa-color.ans
```

Pass an image and an output directory as optional positional arguments. The default image is the project mascot. The generated examples are independent of the built-in tstorm banner.

### Compare facial detail

With Python 3 and Pillow installed, run the face comparison script. It renders the full mascot at 80×40, 100×50, and 160×80 cells, and the original face crop at up to 74×30 cells with and without a contrast boost. The 160×80 version keeps roughly the same character density across the face as the crop. Each directory contains plain ASCII, detailed ASCII, Braille, and color samples. Chafa's ASCII sample uses no dithering.

```sh
./scripts/compare-banner-face.sh
cat bin/banner-face/full-compact/chafa-ascii.txt
cat bin/banner-face/full/chafa-ascii.txt
less -S bin/banner-face/full-detail/chafa-ascii.txt
cat bin/banner-face/face/chafa-ascii.txt
cat bin/banner-face/face-contrast/chafa-ascii.txt
cat bin/banner-face/face/converter-braille.txt
```

Pass a different output directory as the first argument. For a single image at a custom size, set `BANNER_SIZE=WIDTHxHEIGHT` when calling `render-banner-examples.sh`.
