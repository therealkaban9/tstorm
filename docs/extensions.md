# Extending tstorm

The CLI loads and validates YAML through `internal/config` and passes a typed scenario to `internal/localrun`. A run combines a load profile, scheduler, bounded queue, workers, and transport. Network exporters receive encoded or typed data and report delivery counts.

## Profiles

Implement `scheduler.LoadProfile` for the instantaneous rate and `scheduler.Integrator` for exact rate integration and scrape mode. Add a constructor in `internal/profile`, parameter validation and wiring in `config.BuildProfiles`, and the profile name in `tstorm list profiles`. Test the start and end boundaries, empty intervals, and whether splitting an interval preserves its integral.

## Generators

Put signal-specific generation in `internal/telemetry/<signal>`. A generator uses the seed and record sequence number, so its output should be reproducible across worker counts. Workers own their scratch buffers. Queue entries that reference mutable memory must transfer ownership explicitly.

Add new log styles to `StyleNames` and `AppendBody`. Preserve a single logical record for multiline output. Add a trace provider to `traceOperations` in `internal/localrun` so it appears in `SpanProviders`. Test payload content, determinism, size limits, and allocation costs.

## Transports

Accept `context.Context`, bound operation time and concurrency, and reuse a long-lived client or connection pool. Implement `engine.EncodedSink` for encoded payloads. For typed protocols, use the consumer interface in the corresponding runner.

Wire the exporter into scenario validation and resource creation, then add its name to CLI discovery. Classify HTTP 2xx or a successful socket write as unknown delivery when the protocol gives no record-level acknowledgment. Document acknowledgments, retries, compression, and payload limits in the [protocol matrix](protocols.md).

The immutable registry in `internal/registry` checks for duplicate factories and freezes the name list after registration. Runners currently wire their dependencies explicitly.

## Checks

```sh
make check test-race
make test-integration
make schema
make bench BENCH_TAGS=integration
```

Regenerate the schema after changing YAML types. Test new network paths on loopback and against a pinned compatible receiver. Capture CPU and heap profiles before optimizing and compare runs with the same benchmark fixtures.
