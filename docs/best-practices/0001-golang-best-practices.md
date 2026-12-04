# Go Best Practices for Load Generators

Aim for the highest sustainable request rate within the scenario's CPU and memory budget. For string generation, also measure strings and bytes per second.

## Workers and pacing

- Use a fixed number of long-lived workers. For CPU-bound string generation, start with `GOMAXPROCS` and tune with benchmarks. For TCP and HTTP, sweep concurrency. Estimate initial in-flight requests as target RPS multiplied by mean request duration in seconds.
- Keep buffers, pseudorandom number generators, and counters worker-local. Aggregate metrics periodically. Bound queues, track their occupancy, and count drops. Sample detailed traces and logs.
- Include an unpaced mode to measure maximum throughput. For a fixed-RPS profile, schedule starts independently of completions and track lag and missed starts under saturation. Reuse the scheduler timer and honor context cancellation while waiting.

### Concurrency and scheduling

1. At 20,000 RPS and a 5 ms mean operation time, start with 100 in-flight requests. This corresponds to about 100 synchronous HTTP workers. Raise concurrency in steps and compare successful RPS, p99 latency, and generator CPU at each step.
2. Store the planned start time. Measure queue delay from the planned time to the actual start, and request latency from the actual start to completion. Count late and missed starts separately so the report shows the load the server actually received.
3. Bound queue depth and tolerated lag. When a worker becomes available too late, count the missed start according to the overload policy. Limit the size of permitted bursts separately. Stop accepting new work on cancellation and let workers finish within a deadline.
4. Start with worker-local counters and fixed-bucket histograms. Merge bucket counts before calculating p99. Keep scenario names and error categories bounded to make reporting memory predictable.

## TCP and HTTP

- TCP. Reuse a connection and read buffer per worker. Set read and write deadlines. Read according to the protocol, for example with `io.ReadFull` for fixed-length frames. Reconnect if framing is lost. Count completed protocol operations and bytes.
- HTTP. Share an `http.Client` and `http.Transport`. Set timeouts and size connection pools for the concurrency and host count. Give each request its own body reader over shared immutable bytes. Read the response to EOF within the timeout and close the body so HTTP/1.1 connections can be reused. Drain unused bodies into `io.Discard` and account for read errors.

### Practical settings

- **TCP.** For request-response protocols, dedicate a connection to each worker. For variable-length frames, read the header, validate the declared size, and read the payload into the worker buffer. Account for partial writes and bytes already sent. Retry the whole operation only when the scenario and protocol permit it. Count dial, write, and read errors separately.
- **HTTP/1.1.** Set `MaxIdleConnsPerHost` according to how many connections to retain per host and `MaxIdleConns` according to the overall budget. Use `MaxConnsPerHost` when a hard per-host cap is needed. Tune HTTP/2 concurrency separately because each connection can carry multiple streams.
- **HTTP profile.** Record the HTTP version, connection reuse, TLS, compression, and redirect policy. Benchmark fresh connections separately to measure TCP and TLS setup costs and compare them with throughput on a warm pool.
- **Traffic volume.** Record typical request and response sizes, the error rate, and bytes per second in both directions. Once the network saturates, more workers can increase in-flight requests and p99 latency at the same RPS.

## String generation

- Prepare constants and repeated payloads before the run. Use `+` for a few fragments, `strings.Join` for a slice with a delimiter, and `strings.Builder` with `Grow` for iterative assembly. Estimate capacity in bytes.
- If the consumer accepts bytes, build payloads with `append` into a preallocated worker-local `[]byte`. Reset its length with `buf[:0]` after consumption. Append numbers with `strconv.AppendInt` and related functions. Keep `fmt.Sprintf`, repeated `+=`, and unnecessary conversions between strings and bytes out of hot paths.

### Buffers and variable fields

- Share immutable prefixes, suffixes, and prepared payload variants. Encode variable fields directly into the buffer using the format's escaping rules. Preallocate for typical sizes and cap the capacity retained by each worker after rare large messages.
- For synchronous writes, reset the buffer after the consumer finishes reading. When sending through a channel, transfer ownership and return the buffer after processing, or copy the data. Account for HTTP body replays when redirects or retries are enabled.
- Seed workers for reproducible scenarios. Benchmark prepared payloads separately from payloads with unique values to measure generation costs.

## Patterns from reference repositories

- **hey** (`requester/requester.go`). A shared HTTP transport, a fixed worker count, cloned requests with independent readers, and drained response bodies. The `-q` flag sets QPS per worker.
- **boomer** (`_examples/tcp/client.go`, `stats.go`). Long-lived TCP connections with deadlines and a dedicated goroutine for aggregating and periodically reporting metrics. Pace each operation individually if a task performs several operations.
- **pandora** (`core/coreutil/waiter.go`, `core/provider/queue.go`, `core/aggregator/netsample/phout.go`). Lazy timer creation and reuse, a bounded queue of prepared payloads, and buffered output with periodic flushing. Only pool objects when profiling identifies measurable allocation overhead.
- **jennifer** (`README.md`, `jen/file.go`). Generates Go code through `Render(io.Writer)`. If a workload needs the generated templates, render them once during setup and reuse the result.

## Verification

Benchmark generation independently with `go test -bench=. -benchmem` using representative payload sizes and production concurrency levels. Warm up before end-to-end testing and compare target, achieved, and successful RPS alongside p99, errors, CPU, RSS, and network load. Use `pprof` to investigate CPU and allocation bottlenecks.

1. Measure `ns/op`, `B/op`, `allocs/op`, and throughput with `b.SetBytes`. Run serial and parallel benchmarks. Allocate worker state outside the operation loop in parallel benchmarks.
2. Record the Go version, CPU limits, payload sizes, protocol, and worker settings in end-to-end tests. Change one parameter at a time and repeat with the same warmup. Compare generator CPU seconds per million successful operations.
3. Measure the generator's ceiling against a simple receiver and observe CPU usage, network load, and queues on both sides. Remove receiver or network bottlenecks when isolating generator capacity. Measure the real backend separately.
4. Profile under steady load. Start with a CPU profile for high CPU usage, an allocation profile for frequent garbage collection, and blocking profiles when workers spend time waiting on channels or locks.

See [benchmark commands and results](../performance.md) for reproducible measurements.

## Code examples

These examples use Go 1.23 or later and the standard library. Each function illustrates one part of a load generator.

### Workers, concurrency sizing, and shutdown

For CPU-bound workloads, start with `runtime.GOMAXPROCS(0)`. For network workloads, start with `initialWorkers(20_000, 5*time.Millisecond)`. Use the `newStep` factory to allocate each worker's buffer, RNG, and counters. A paced step waits for queued work. An unpaced step immediately starts an operation. The step must honor cancellation while waiting for work and during network I/O.

```go
func initialWorkers(rps float64, mean time.Duration) int {
	return max(1, int(math.Ceil(rps*mean.Seconds())))
}

func startWorkers(ctx context.Context, n int, newStep func(int) func(context.Context) bool) <-chan struct{} {
	var wg sync.WaitGroup
	for id := 0; id < n; id++ {
		step := newStep(id)
		wg.Add(1)
		go func() {
			defer wg.Done()
			for ctx.Err() == nil {
				if !step(ctx) {
					return
				}
			}
		}()
	}

	done := make(chan struct{})
	go func() {
		wg.Wait()
		close(done)
	}()
	return done
}

func waitWorkers(done <-chan struct{}, grace time.Duration) error {
	timer := time.NewTimer(grace)
	defer timer.Stop()
	select {
	case <-done:
		return nil
	case <-timer.C:
		return context.DeadlineExceeded
	}
}
```

Cancel the run context first, then call `waitWorkers`. A returned error means some workers are still running.

### Fixed RPS, bounded queues, and lateness

Create the queue with `make(chan time.Time, queueSize)`. The scheduler skips overdue intervals to avoid replaying a burst after a pause. It owns the write side of the queue and closes it on exit. The interval is rounded to nanoseconds. Use fractional carry when that rounding materially affects the target rate.

```go
func schedule(ctx context.Context, jobs chan<- time.Time, interval time.Duration) (missed uint64) {
	defer close(jobs)
	if interval <= 0 {
		panic("schedule interval must be positive")
	}

	timer := time.NewTimer(0)
	defer timer.Stop()
	next := time.Now()

	for {
		select {
		case <-ctx.Done():
			return missed
		case <-timer.C:
		}

		// Skip whole intervals after a pause while preserving the original cadence.
		overdue := max(int64(0), int64(time.Since(next)/interval))
		missed += uint64(overdue)
		next = next.Add(time.Duration(overdue) * interval)

		select {
		case <-ctx.Done():
			return missed
		case jobs <- next:
		default:
			missed++
		}

		next = next.Add(interval)
		timer.Reset(time.Until(next))
	}
}

func runScheduled(ctx context.Context, jobs <-chan time.Time, maxLag time.Duration,
	fire func(context.Context) error, record func(queue, elapsed time.Duration, err error),
	skip func()) bool {
	select {
	case <-ctx.Done():
		return false
	case planned, ok := <-jobs:
		if !ok || ctx.Err() != nil {
			return false
		}
		start := time.Now()
		queue := start.Sub(planned)
		if queue > maxLag {
			skip()
			return true
		}
		err := fire(ctx)
		record(queue, time.Since(start), err)
		return true
	}
}
```

Call `runScheduled` in a loop until it returns `false`. Add up missed starts from the scheduler and workers. Sample the queue depth with `len(jobs)`. If bursts are allowed, cap starts per scheduler iteration.

### Worker-local metrics, aggregation, and sampled tracing

Each worker records measurements in its own histogram. At the end of a batch, it can send a copy of the bucket array through a bounded queue and clear the local buckets after a successful send. On shutdown, publish the remaining counts while the collector is still accepting data. Keep separate histograms for queue delay and operation latency.

```go
var latencyBounds = [...]time.Duration{
	time.Millisecond, 5 * time.Millisecond, 10 * time.Millisecond,
	50 * time.Millisecond, 100 * time.Millisecond, time.Second,
}

type histogram [len(latencyBounds) + 1]uint64

func (h *histogram) observe(elapsed time.Duration) {
	for i, upper := range latencyBounds {
		if elapsed <= upper {
			h[i]++
			return
		}
	}
	h[len(latencyBounds)]++
}

func (h *histogram) merge(batch histogram) {
	for i, count := range batch {
		h[i] += count
	}
}

func (h *histogram) publish(out chan<- histogram) bool {
	select {
	case out <- *h:
		*h = histogram{}
		return true
	default:
		return false
	}
}

func (h histogram) p99() (upper time.Duration, found bool) {
	var total, count uint64
	for _, n := range h {
		total += n
	}
	if total == 0 {
		return 0, false
	}
	rank := total - total/100
	for i, bound := range latencyBounds {
		count += h[i]
		if count >= rank {
			return bound, true
		}
	}
	return 0, false // p99 exceeds the largest configured bucket boundary.
}

func traceRequest(req *http.Request, requestID, every uint64, onConn func(bool)) *http.Request {
	if every == 0 || requestID%every != 0 {
		return req
	}
	trace := &httptrace.ClientTrace{
		GotConn: func(info httptrace.GotConnInfo) { onConn(info.Reused) },
	}
	return req.WithContext(httptrace.WithClientTrace(req.Context(), trace))
}
```

Group errors into fixed categories such as `dial`, `write`, `read`, and `timeout`. The trace handler must support concurrent calls.

### TCP connections, framing, and deadlines

Each frame starts with a four-byte big-endian payload length. The worker owns its socket and buffer. Set `dialer.Timeout` when creating the `net.Dialer`. Byte counters account for partial operations. A failed operation closes the socket, and the next call reconnects. The configured deadline bounds cancellation latency during the exchange.

```go
type tcpWorker struct {
	dialer net.Dialer
	addr   string
	conn   net.Conn
	buf    []byte
}

func (w *tcpWorker) close() {
	if w.conn != nil {
		_ = w.conn.Close()
		w.conn = nil
	}
}

func (w *tcpWorker) exchange(ctx context.Context, frame []byte,
	timeout time.Duration) (out, in int, err error) {
	if err := ctx.Err(); err != nil {
		return 0, 0, err
	}
	if w.conn == nil {
		w.conn, err = w.dialer.DialContext(ctx, "tcp", w.addr)
		if err != nil {
			return 0, 0, fmt.Errorf("dial: %w", err)
		}
	}
	defer func() {
		if err != nil {
			w.close()
		}
	}()

	deadline := time.Now().Add(timeout)
	if limit, ok := ctx.Deadline(); ok && limit.Before(deadline) {
		deadline = limit
	}
	if err := w.conn.SetDeadline(deadline); err != nil {
		return 0, 0, fmt.Errorf("deadline: %w", err)
	}
	for out < len(frame) {
		n, writeErr := w.conn.Write(frame[out:])
		out += n
		if writeErr != nil {
			return out, 0, fmt.Errorf("write: %w", writeErr)
		}
		if n == 0 {
			return out, 0, io.ErrShortWrite
		}
	}

	var header [4]byte
	in, err = io.ReadFull(w.conn, header[:])
	if err != nil {
		return out, in, fmt.Errorf("read header: %w", err)
	}
	length := binary.BigEndian.Uint32(header[:])
	if uint64(length) > uint64(len(w.buf)) {
		return out, in, fmt.Errorf("frame too large: %d bytes", length)
	}
	n, err := io.ReadFull(w.conn, w.buf[:int(length)])
	if err != nil {
		return out, in + n, fmt.Errorf("read body: %w", err)
	}
	return out, in + n, nil
}
```

Count a successful operation after the full reply has been read and any protocol-specific result has been validated. A fixed-length frame requires only one `io.ReadFull` call with a slice of the right size. Use `defer worker.close()` when starting the worker.

### HTTP transport, request bodies, and traffic accounting

Share one client per run. `preferHTTP2` enables HTTP/2 negotiation over TLS. Read the negotiated version from `resp.Proto`. Call `client.CloseIdleConnections()` after the workers finish. Use `keepAlive` to benchmark warm and fresh connections separately.

```go
func httpClient(perHost, totalIdle int, preferHTTP2, keepAlive, compress bool) *http.Client {
	transport := &http.Transport{
		DialContext:         (&net.Dialer{Timeout: time.Second}).DialContext,
		TLSHandshakeTimeout: time.Second,
		IdleConnTimeout:     30 * time.Second,
		MaxIdleConnsPerHost: perHost,
		MaxIdleConns:        totalIdle,
		MaxConnsPerHost:     perHost,
		ForceAttemptHTTP2:   preferHTTP2,
		DisableKeepAlives:   !keepAlive,
		DisableCompression:  !compress,
	}
	return &http.Client{
		Transport: transport,
		Timeout:   3 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}

func sendHTTP(ctx context.Context, client *http.Client, target string, payload []byte) (
	status int, protocol string, bodyBytes int64, err error,
) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, target, bytes.NewReader(payload))
	if err != nil {
		return 0, "", 0, err
	}

	resp, err := client.Do(req)
	if err != nil {
		return 0, "", 0, err
	}
	bodyBytes, readErr := io.Copy(io.Discard, resp.Body)
	closeErr := resp.Body.Close()
	return resp.StatusCode, resp.Proto, bodyBytes, errors.Join(readErr, closeErr)
}
```

`bytes.NewReader` gives each request an independent position. The client can recreate the body through `GetBody`, so shared payload bytes must remain immutable. `len(payload)` is the request body size. `bodyBytes` is the response body size as read, after decompression if automatic decompression is enabled. Measure wire throughput using network interface counter deltas.

### String assembly, encoding, and buffer ownership

```go
func shortLine(key, value string) string {
	return key + "=" + value
}

func csvColumns(escapedFields []string) string {
	return strings.Join(escapedFields, ",")
}

func lines(parts []string) string {
	var size int
	for _, part := range parts {
		size += len(part) + 1
	}
	var b strings.Builder
	b.Grow(size)
	for _, part := range parts {
		b.WriteString(part)
		b.WriteByte('\n')
	}
	return b.String()
}

func encodeMetric(buf []byte, id int64, label string) []byte {
	buf = append(buf[:0], "requests_total{id=\""...)
	buf = strconv.AppendInt(buf, id, 10)
	buf = append(buf, "\",worker=\""...)
	for i := 0; i < len(label); i++ {
		switch label[i] {
		case '\\', '"':
			buf = append(buf, '\\', label[i])
		case '\n':
			buf = append(buf, '\\', 'n')
		default:
			buf = append(buf, label[i])
		}
	}
	return append(buf, "\"} 1\n"...)
}

func resetBuffer(buf []byte, retainLimit int) []byte {
	if cap(buf) > retainLimit {
		return nil
	}
	return buf[:0]
}

func enqueueCopy(ctx context.Context, out chan<- []byte, buf []byte) error {
	payload := bytes.Clone(buf)
	select {
	case <-ctx.Done():
		return ctx.Err()
	case out <- payload:
		return nil
	}
}

func workerRand(seed int64, workerID int) *rand.Rand {
	return rand.New(rand.NewSource(seed + int64(workerID)))
}
```

`encodeMetric` accepts a UTF-8 label value and escapes it for the Prometheus text format. For a synchronous consumer, reset the buffer after `Write` returns. After a successful `enqueueCopy`, the worker can reuse its buffer because the receiver owns a copy. For a zero-copy transfer, send ownership of the buffer and return it through a bounded queue after consumption.

### Applying patterns from the reference repositories

- **hey.** Use `httpClient` and `sendHTTP` from the earlier example. If the limiter is per worker, divide the total rate by the worker count with `totalRPS / float64(workers)`. Use a single `schedule` queue for a global profile.
- **boomer.** Reuse a `tcpWorker` within a long-lived worker. To pace individual operations, call `runScheduled` before each exchange and have its `fire` callback perform one `exchange`. Aggregate metrics with `histogram.merge`.
- **pandora.** Use the bounded queue and timer from `schedule`. The following example flushes aggregated rows periodically. Finish output by closing the channel after publishing the final aggregate.
- **jennifer.** Call `preparePayload(file.Render)` on a file instance. Share the returned slice between workers as immutable data.

```go
func writeReports(dst io.Writer, rows <-chan string, interval time.Duration) error {
	buf := bufio.NewWriterSize(dst, 64<<10)
	tick := time.NewTicker(interval)
	defer tick.Stop()
	for {
		select {
		case row, ok := <-rows:
			if !ok {
				return buf.Flush()
			}
			if _, err := buf.WriteString(row); err != nil {
				return err
			}
		case <-tick.C:
			if err := buf.Flush(); err != nil {
				return err
			}
		}
	}
}

func preparePayload(render func(io.Writer) error) ([]byte, error) {
	var buf bytes.Buffer
	if err := render(&buf); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}
```

To transfer a payload without copying, get a `*bytes.Buffer` from a pool, pass it through a bounded channel, and return it after processing. Consider this when profiling shows significant allocations at worker boundaries. The receiver returns the buffer after a successful send, and the sender returns it if the wait is canceled.

```go
var payloadPool = sync.Pool{
	New: func() any { return bytes.NewBuffer(make([]byte, 0, 512)) },
}

func releasePayload(buf *bytes.Buffer) {
	if buf.Cap() <= 64<<10 {
		buf.Reset()
		payloadPool.Put(buf)
	}
}

func enqueueOwned(ctx context.Context, out chan<- *bytes.Buffer, buf *bytes.Buffer) error {
	select {
	case out <- buf:
		return nil
	case <-ctx.Done():
		releasePayload(buf)
		return ctx.Err()
	}
}
```

### Benchmarks, reference receiver, and profiles

This microbenchmark compares prepared payloads with generated payloads of the same size. Workers reserve ranges of unique IDs, so each batch incurs one shared atomic operation. A `bytes.Buffer` models a consumer that copies data into its own buffer.

```go
func BenchmarkPayload(b *testing.B) {
	for _, generate := range []bool{false, true} {
		name := "prepared"
		if generate {
			name = "unique"
		}
		b.Run(name, func(b *testing.B) {
			const firstID = int64(1_000_000_000_000)
			const batch = 1024
			prepared := encodeMetric(nil, firstID, "example")
			b.SetBytes(int64(len(prepared)))
			b.ReportAllocs()
			var next atomic.Int64
			next.Store(firstID)
			b.RunParallel(func(pb *testing.PB) {
				var dst bytes.Buffer
				buf := make([]byte, 0, len(prepared))
				var id, end int64
				for pb.Next() {
					payload := prepared
					if generate {
						if id == end {
							end = next.Add(batch)
							id = end - batch
						}
						buf = encodeMetric(buf, id, "example")
						id++
						payload = buf
					}
					dst.Reset()
					dst.Write(payload)
				}
				runtime.KeepAlive(&dst)
			})
		})
	}
}

func discardHTTP(w http.ResponseWriter, r *http.Request) {
	if _, err := io.Copy(io.Discard, r.Body); err != nil {
		http.Error(w, "bad body", http.StatusBadRequest)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func cpuSecondsPerMillion(cpuSeconds float64, successes uint64) (float64, bool) {
	if successes == 0 {
		return 0, false
	}
	return cpuSeconds * 1_000_000 / float64(successes), true
}
```

```sh
go version
go test -run='^$' -bench=BenchmarkPayload -benchmem -cpu=1,2,4,8 -count=5
go test -run='^$' -bench=BenchmarkPayload -benchtime=5s -cpuprofile=/tmp/generator-cpu.pprof -o /tmp/generator-bench.test
go tool pprof -top /tmp/generator-bench.test /tmp/generator-cpu.pprof
go test -run='^$' -bench=BenchmarkPayload -memprofile=/tmp/generator-mem.pprof -o /tmp/generator-bench.test
go tool pprof -top -alloc_space /tmp/generator-bench.test /tmp/generator-mem.pprof
```

For an end-to-end test, register `discardHTTP` on a separate receiver with network deadlines. After warming up, capture changes in CPU time, network bytes, and request counters over the same interval. Run the same profile against the real server and save the settings with the results.

If the end-to-end test runs as a Go benchmark, capture blocking data in a separate run.

```sh
go test -run='^$' -bench='^BenchmarkEndToEnd$' -benchtime=10s -blockprofile=/tmp/generator-block.pprof -o /tmp/generator-e2e.test
go tool pprof -top /tmp/generator-e2e.test /tmp/generator-block.pprof
```
