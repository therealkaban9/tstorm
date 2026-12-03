# AGENTS.md

## Project Principles
- Build production-grade, maintainable, idiomatic Go applications.
- Prefer simplicity, explicit behavior, composition, and small packages.
- Avoid speculative abstractions, unnecessary dependencies, and global state.
- Keep business logic independent of CLI, configuration, and transport layers.
- Define small interfaces at the consumer boundary.
- Use constructor-based dependency injection; avoid DI frameworks.
- Use explicit initialization and compile-time plugin registration.

## Go Conventions
- Follow Effective Go, Go Code Review Comments, and standard library conventions.
- Use gofmt, goimports, go vet, golangci-lint, and govulncheck.
- Prefer concrete types internally and interfaces at extension boundaries.
- Accept interfaces when useful; return concrete types by default.
- Wrap errors using %w and preserve errors.Is/errors.As compatibility.
- Never ignore errors unless explicitly justified.
- Do not panic in normal execution paths.
- Pass context.Context as the first argument for cancellable operations.
- Never store request-scoped contexts in long-lived structs.
- Use slog for structured logging with configurable levels.
- Document exported types and non-obvious behavior.

## Architecture
- Keep executable entry points under cmd/ and implementation under internal/.
- Avoid generic utils, helpers, common, and miscellaneous packages.
- Separate generation, scheduling, encoding, transport, and configuration.
- Keep dependencies directional and prevent cyclic imports.
- Validate configuration before starting workers or opening connections.
- Version configuration schemas and document compatibility guarantees.

## Load Generation
- Support open-loop scheduling independently of backend response latency.
- Use bounded worker pools, bounded queues, and bounded in-flight requests.
- Never create an unbounded goroutine per generated event.
- Make overload behavior explicit: block, drop, or fail.
- Reuse HTTP clients, transports, gRPC channels, and connections.
- Batch records by item count, byte size, and flush interval.
- Avoid time.Sleep per event; schedule using monotonic elapsed time.
- Track scheduled, generated, attempted, accepted, failed, and dropped work.
- Separate scheduling delay from generation and export latency.
- Define rate units explicitly: samples/s, logs/s, traces/s, or spans/s.
- Implement bounded retries with exponential backoff and jitter.
- Prevent retry storms and expose retry amplification.
- Use deterministic, worker-local random number generators.
- Keep fake data generation outside hot paths when practical.
- Precompute reusable templates and immutable label sets.
- Minimize allocations, reflection, formatting, and copying in hot paths.
- Preallocate slices where capacity can be estimated safely.
- Use sync.Pool only when benchmarks demonstrate measurable benefits.
- Never reuse mutable buffers before ownership has been released.
- Prefer worker-local counters or atomics over contended global locks.
- Avoid synchronous logging for every generated event.
- Make CPU, memory, queue, concurrency, and cardinality limits configurable.
- Expose internal metrics, health endpoints, and optional pprof.
- Profile before optimizing; benchmark before and after each optimization.

## Reliability
- Implement graceful shutdown using signal.NotifyContext.
- Stop scheduling, drain queues within a deadline, flush, and close resources.
- Ensure all goroutines have an explicit termination path.
- Use explicit network timeouts and context cancellation.
- Redact credentials and sensitive configuration from logs and reports.
- Disable TLS verification only through an explicit unsafe option.
- Never send synthetic traffic to unspecified external destinations.

## Testing
- Use table-driven unit tests and deterministic fixtures.
- Inject clocks and random sources when testing time-dependent behavior.
- Avoid real sleeps and external network dependencies in unit tests.
- Test cancellation, backpressure, retries, timeouts, and shutdown.
- Run race detection and fuzz protocol/configuration parsing.
- Add benchmarks with allocation reporting for all hot paths.
- Verify protocol compatibility against real backends in E2E tests.
- Do not change tests merely to hide implementation defects.

## Delivery
- Keep builds reproducible and dependencies pinned.
- Maintain README, architecture documentation, and configuration examples.
- Provide Makefile targets for build, test, lint, bench, and local sandbox.
- Run gofmt, go vet, tests, and lint before completing a change.
- Do not claim features are implemented without passing relevant tests.
- Document assumptions, unsupported capabilities, and performance limitations.
