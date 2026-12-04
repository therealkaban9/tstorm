# Performance smoke tests

Measured on December 4, 2026 on macOS arm64 with an Apple M4 Pro and Go 1.27.4. Each benchmark ran three times for 100 ms with `GOMAXPROCS` set to 1 and 4. The table shows medians at 4. These results are local reference points. A controlled 8 vCPU / 16 GiB regression baseline and a long soak are still pending.

```sh
go version
go test -tags=integration -run='^$' \
  -bench='Benchmark(LogStrings|StringConstruction|FixedWorkers|SchedulerFanoutDiscard|HTTPExporter|GRPCExporter|OTLPProtoMarshal|GRPCInProcess)$' \
  -benchmem -benchtime=100ms -count=3 -cpu=1,4 \
  ./internal/telemetry/logs ./internal/engine ./internal/exporter
```

| Scenario | ns/op | B/op | allocs/op | Notes |
| --- | ---: | ---: | ---: | --- |
| Prefix and number, reused `[]byte` | 8.46 | 0 | 0 | 55 bytes per operation |
| Same payload as a string via `strings.Builder` | 22.66 | 64 | 1 | 55 bytes per operation |
| JSON log | 13.05 | 0 | 0 | Parallel encoding of a prepared record |
| Multiline stack trace in JSON | 101.2 | 0 | 0 | Parallel encoding |
| Large UTF-8 payload in JSON | 4,757 | 3 | 0 | One buffer per benchmark worker |
| Queue and 4 workers | 182.3 | 2 | 0 | Submit and process one item |
| Scheduler → fan-out → 2 discard sinks | 4,692 | 332 | 6 | 10 batch ticks per operation, with missed work under saturation |
| HTTP/1.1 TLS, warm pool, 128 records | 12,778 | 6,350 | 76 | 78,260 req/s, p99 ≤ 262 µs |
| HTTP/2 TLS, warm pool, 128 records | 20,433 | 7,284 | 87 | 48,940 req/s, p99 ≤ 262 µs |
| OTLP gRPC TLS, warm channel, 128 records | 39,879 | 51,759 | 676 | 25,076 req/s, p99 ≤ 524 µs |
| OTLP gRPC TLS, new channel, 128 records | 431,743 | 297,498 | 2,201 | 2,316 req/s, p99 ≤ 4,194 µs |

The fan-out benchmark uses simulated time and a prepared payload. HTTP and gRPC run the exporter and a simple loopback receiver in the same process, so transport allocations include both sides. The p99 value is the upper bucket boundary. Parallel `ns/op` measures throughput.

Run `make bench BENCH_TAGS=integration` and compare compatible output files with `make bench-compare BASELINE=<path>`. Capture CPU and heap profiles separately using `make profile-cpu` and `make profile-heap`. Set `PKG`, `BENCH`, and, for network benchmarks, `BENCH_TAGS=integration`.

## 90-second JSON-to-discard run

Same Mac and Go version. The run targeted 100,000 records/s with four workers, `GOMAXPROCS=4`, and seed 42. Add the following settings to `configs/examples/logs.yaml` and save it as `soak.yaml`.

```yaml
observability:
  metrics: {enabled: true, listen: "127.0.0.1:39193"}
  health: {enabled: true}
```

```sh
go build -trimpath -o /tmp/tstorm-soak ./cmd/tstorm
GOMAXPROCS=4 /tmp/tstorm-soak run logs --config soak.yaml \
  --duration 90s --rate 100000 --workers 4 --seed 42 2>soak.stderr
sed -n '/^{/p' soak.stderr | jq .
```

| Metric | Value |
| --- | ---: |
| Scheduled | 9,000,000 |
| Processed | 8,873,305 |
| Achieved rate | 98,592 records/s |
| Missed by scheduler | 126,695 (1.41%) |
| Evicted / remaining in queue | 0 / 0 |
| Peak queue occupancy | 64,000 bytes |
| Maximum scheduler lag | 10.88 ms |
| Reported peak RSS | 15,695,872 bytes |
| Reported peak Go heap | 2,003,856 bytes |
| Maximum goroutines across 29 scrapes | 22 |

Self-metrics were scraped over loopback about every three seconds. The goroutine count includes the scrape handler. Peak RSS comes from the process report. The run used a discard exporter.

## Syslog TCP loopback

```sh
go test -tags=integration ./internal/exporter -run='^$' \
  -bench='^BenchmarkSyslogTCP$' -benchmem -benchtime=100ms -count=3 -cpu=1,4
```

At four CPUs on the Apple M4 Pro, the median was 2,021 ns per batch of 128 prepared frames. Skipping timer allocation when a pooled connection was available reduced allocations per send from 11 to 4 and memory per send from 904 to 264 bytes. The loopback receiver reads the stream into discard.
