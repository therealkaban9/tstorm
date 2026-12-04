# tstorm

A Go load generator for observability pipelines. Generate synthetic metrics, logs, and traces with bounded concurrency, configurable load profiles, and Prometheus self-metrics.

## Quick start

```sh
make build
./bin/tstorm run logs --config configs/examples/logs.yaml --duration 1s --rate 1000
```

The example sends synthetic logs to a local discard sink and reports the result on stderr.

## Documentation

- [Trace load testing and Kubernetes](docs/trace-load.md)
- [Local sandbox and CLI usage](docs/usage.md)
- [Protocol compatibility](docs/protocols.md)
- [Benchmarks](docs/performance.md)
- [Extension guide](docs/extensions.md)
- [Go load generator best practices](docs/best-practices/0001-golang-best-practices.md)
