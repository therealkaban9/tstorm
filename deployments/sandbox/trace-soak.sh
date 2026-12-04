#!/bin/sh
set -eu

: "${TSTORM_TRACE_ENDPOINT:?set the OTLP HTTP URL explicitly}"
binary=${1:-./bin/tstorm}
duration=${TSTORM_TRACE_SOAK_DURATION:-15m}
mode=${TSTORM_TRACE_SOAK_MODE:-batched}
port_base=${TSTORM_TRACE_PORT_BASE:-39130}
case $mode in
  batched) items=64 ;;
  requests) items=1 ;;
  *) echo "TSTORM_TRACE_SOAK_MODE must be batched or requests" >&2; exit 2 ;;
esac
case $port_base in
  ''|*[!0-9]*) echo "invalid TSTORM_TRACE_PORT_BASE" >&2; exit 2 ;;
esac
if [ "$port_base" -lt 1024 ] || [ "$port_base" -gt 65530 ]; then
  echo "TSTORM_TRACE_PORT_BASE must be between 1024 and 65530" >&2
  exit 2
fi
command -v jq >/dev/null

out=$(mktemp -d "${TMPDIR:-/tmp}/tstorm-trace-soak.XXXXXX")
run_id=${out##*/}
printf 'Trace soak results: %s\n' "$out"
pids=""
cleanup() {
  for pid in $pids; do
    kill -TERM "$pid" 2>/dev/null || true
  done
  for pid in $pids; do
    wait "$pid" 2>/dev/null || true
  done
}
trap 'cleanup; exit 130' INT TERM
for replica in 1 2 3 4 5; do
  port=$((port_base + replica))
  sed -e "s/max_items: 64/max_items: $items/" -e "s/0.0.0.0:9090/127.0.0.1:$port/" \
    configs/examples/trace-load/production.yaml > "$out/replica-$replica.yaml"
  TSTORM_TRACE_RUN_ID="$run_id" TSTORM_TRACE_NAMESPACE="$run_id-$replica" "$binary" run traces \
    --config "$out/replica-$replica.yaml" --duration "$duration" \
    > "$out/replica-$replica.stdout" 2> "$out/replica-$replica.jsonl" &
  pids="$pids $!"
done
failed=0
for pid in $pids; do
  if ! wait "$pid"; then failed=1; fi
done
trap - INT TERM
jq -s '
  [.[] | select(.msg == "trace workload summary")] |
  {
    replicas: length,
    completed: (map(select(.outcome == "completed")) | length),
    generated: (map(.generated_traces) | add),
    attempts: (map(.export_attempts) | add),
    accepted_spans: (map(.accepted_spans) | add),
    scheduled: (map(.scheduled_traces) | add),
    unconfirmed_spans: (map(.generated_spans - .accepted_spans) | add)
  }
' "$out"/*.jsonl | tee "$out/summary.json"
jq -e '.replicas == 5 and .completed == 5' "$out/summary.json" >/dev/null
exit "$failed"
