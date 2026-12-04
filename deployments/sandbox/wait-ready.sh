#!/bin/sh
set -eu

timeout=${TSTORM_SANDBOX_READY_TIMEOUT:-90}
case $timeout in
  ''|*[!0-9]*) echo "TSTORM_SANDBOX_READY_TIMEOUT must be a positive number of seconds" >&2; exit 2 ;;
esac
if [ "$timeout" -le 0 ]; then
  echo "TSTORM_SANDBOX_READY_TIMEOUT must be a positive number of seconds" >&2
  exit 2
fi

start=$(date +%s)
while read -r service port endpoint; do
  address=$("$@" compose --profile core port "$service" "$port")
  case $address in
    127.0.0.1:*) ;;
    *) echo "Unexpected admin binding for $service: $address" >&2; exit 1 ;;
  esac
  while ! curl --noproxy '*' --fail --silent --max-time 2 "http://$address$endpoint" >/dev/null; do
    now=$(date +%s)
    if [ "$((now - start))" -ge "$timeout" ]; then
      echo "$service did not become ready at $address$endpoint" >&2
      exit 1
    fi
    sleep 1
  done
  printf '%s ready\n' "$service"
done <<'ENDPOINTS'
tstorm-scrape 9091 /metrics
prometheus 9090 /-/ready
victoriametrics 8428 /health
victorialogs 9428 /health
victoriatraces 10428 /health
tempo 3200 /ready
collector 13133 /
grafana 3000 /api/health
ENDPOINTS
