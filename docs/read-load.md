# HTTP read load

Use `tstorm read` to repeat one query against a backend at a target rate. The commands below each schedule five HTTP requests per second for 30 seconds.

```sh
./bin/tstorm read prometheus --url http://localhost:9090 --query 'up' --rps 5
./bin/tstorm read victoriametrics --url http://localhost:8428 --query 'up' --rps 5
./bin/tstorm read victorialogs --url http://localhost:9428 --query 'service:api' --rps 5
./bin/tstorm read tempo --url http://localhost:3200 --query '{ status = error }' --rps 5
./bin/tstorm read victoriatraces --url http://localhost:10428 --query '{ status = error }' --rps 5
```

Prometheus and VictoriaMetrics run instant queries. VictoriaLogs runs LogsQL searches. Tempo and VictoriaTraces run TraceQL searches. Log and trace searches use a rolling `--lookback` of 5 minutes and a `--limit` of 20 results by default. For Tempo or VictoriaTraces, pass `--trace-id` in place of `--query` to fetch a specific trace. Point `--url` at the query service, including any deployment path prefix such as `/select/0/prometheus` for VictoriaMetrics cluster. Use `--token-env` to name an environment variable that holds a bearer token. See the [Prometheus HTTP API](https://prometheus.io/docs/prometheus/latest/querying/api/), [VictoriaLogs query API](https://docs.victoriametrics.com/victorialogs/querying/), [Tempo query API](https://grafana.com/docs/tempo/latest/api_docs/), and [VictoriaTraces query API](https://docs.victoriametrics.com/victoriatraces/querying/).

Each invocation has its own rate and can run alongside `tstorm run`. The open-loop scheduler drops a request when all workers are busy. Tune concurrency with `--workers` (default 8), the per-request deadline with `--timeout` (default 5 seconds), and the response read limit with `--max-response-bytes` (default 16 MiB). At the end of `--duration`, in-flight requests can finish within their deadlines. SIGINT and SIGTERM cancel them immediately.

The JSON report goes to stdout and includes scheduled, attempted, successful, failed and dropped requests, plus mean HTTP latency through the response read. Success means HTTP 2xx with a body read to EOF within the byte limit. Response payloads are discarded, so empty results also count as successful reads. HTTP outcomes are reported as counters and do not determine the process exit code.
