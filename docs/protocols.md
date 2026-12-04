# Protocol compatibility

| Path | Payload | Compression and precision | Delivery outcome | Verified environment |
| --- | --- | --- | --- | --- |
| `serve prometheus`, Prometheus Text 0.0.4 | Counter, gauge, classic histogram, summary | Uncompressed snapshot with implicit scrape timestamp | Prometheus pull | Docker Compose Prometheus, verified with PromQL |
| `serve prometheus`, OpenMetrics 1.0 | Same metric types and unit metadata | Uncompressed snapshot with implicit scrape timestamp | Media type negotiation | Docker Compose Prometheus, verified with PromQL |
| `serve prometheus`, `file` | Prometheus Text or OpenMetrics | Atomic replacement of the full snapshot | Published after rename | Local CLI smoke test |
| Remote Write 1.0 | CLI counter and gauge. The encoder also expands classic histograms and summaries into scalar series. | Snappy block, millisecond timestamps | HTTP 2xx is recorded as `unknown` | VictoriaMetrics series readback through its HTTP API |
| OTLP metrics over HTTP/gRPC | Cumulative monotonic sum and gauge, resource and scope metadata | Uncompressed HTTP Protobuf, optional gzip on gRPC, nanosecond timestamps | Partial success reports rejected points | HTTP through Collector to VictoriaMetrics, gRPC loopback |
| OTLP logs over HTTP/gRPC | Body, severity, resource service name, and scope | Uncompressed HTTP Protobuf, optional gzip on gRPC, nanosecond timestamps | Partial success reports rejected records | HTTP through Collector to VictoriaLogs, gRPC loopback |
| OTLP traces over HTTP/gRPC | Trace and span IDs, parents, timestamps, status, events, and links | Uncompressed HTTP Protobuf, optional gzip on gRPC, nanosecond timestamps | Partial success reports rejected spans | Tempo directly over HTTP and gRPC, VictoriaTraces directly over HTTP, and both through Collector |
| VictoriaLogs JSON Lines | NDJSON with `message`, `timestamp`, and `service` | Optional gzip, RFC 3339 with fractional seconds | HTTP 2xx is recorded as `unknown` | VictoriaLogs readback through LogsQL |
| Local `stdout`, `file`, and `discard` | One NDJSON object per log record. Discard also supports metrics and traces. | Uncompressed | Local write or processing completed | Unit and CLI smoke tests |
| Syslog TCP | RFC 5424-style message with RFC 6587 octet-counted framing | Plain TCP, UTC timestamps, uncompressed | A successful socket write is recorded as `unknown` | Loopback framing and connection reuse |
| Syslog UDP | One RFC 5424-style message per datagram | Plain UDP, at most 480 bytes per datagram, uncompressed | A successful socket write is recorded as `unknown` | Loopback datagram boundaries |

## Limits

- CLI push supports scalar metrics. Native and gauge histograms, exemplars, and stale markers are unavailable in push mode.
- `active_series` counts logical series. Pull encoding expands one histogram or summary update into multiple lines.
- OTLP rejection counts identify the number of rejected records. The client skips batch replay after partial success.
- Set `retry_unknown` explicitly to allow retrying unknown delivery outcomes. Retries after a timeout may duplicate data.
- TLS uses the system trust store. OTLP and VictoriaLogs also accept a custom CA. Use plain syslog on a local bench or an explicitly configured test network.
