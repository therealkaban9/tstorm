GO ?= go
GOFMT ?= gofmt
BIN ?= ./bin/tstorm
ARTIFACTS ?= ./bin/test-results
BENCH ?= .
BENCH_COUNT ?= 5
BENCH_TAGS ?=
FUZZ_TIME ?= 5s
GOLANGCI_LINT_VERSION := v2.14.0
GOVULNCHECK_VERSION := v1.10.0
BENCHSTAT_VERSION := v0.0.0-20230113213139-801c7ef9e5c5

.PHONY: build install fmt fmt-check lint vet vuln check test test-race test-cover \
	test-integration test-e2e test-all fuzz bench bench-compare profile-cpu profile-heap

build:
	$(GO) build -o $(BIN) ./cmd/tstorm

install:
	$(GO) install ./cmd/tstorm

fmt:
	$(GOFMT) -w cmd
	@if test -d internal; then $(GOFMT) -w internal; fi

fmt-check:
	@files=$$($(GOFMT) -l cmd); \
	if test -d internal; then files="$$files$$($(GOFMT) -l internal)"; fi; \
	if test -n "$$files"; then printf '%s\n' "$$files"; exit 1; fi

lint:
	$(GO) run github.com/golangci/golangci-lint/v2/cmd/golangci-lint@$(GOLANGCI_LINT_VERSION) run ./...

vet:
	$(GO) vet ./...

vuln:
	$(GO) run golang.org/x/vuln/cmd/govulncheck@$(GOVULNCHECK_VERSION) ./...

check: fmt-check vet lint vuln test

test:
	$(GO) test ./...

test-race:
	$(GO) test -race ./...

test-cover:
	mkdir -p $(ARTIFACTS)
	$(GO) test -coverprofile=$(ARTIFACTS)/coverage.out ./...

test-integration:
	$(GO) test -tags=integration ./...

test-e2e:
	$(GO) test -tags=e2e ./...

test-all: test test-race test-cover test-integration test-e2e

fuzz:
	@set -e; packages=$$($(GO) list ./...); \
	for pkg in $$packages; do \
		targets=$$($(GO) test -list '^Fuzz' "$$pkg"); \
		for target in $$(printf '%s\n' "$$targets" | awk '/^Fuzz[[:alnum:]_]+$$/'); do \
			$(GO) test -run='^$$' -fuzz="^$$target$$" -fuzztime=$(FUZZ_TIME) "$$pkg"; \
		done; \
	done

bench:
	mkdir -p $(ARTIFACTS)
	$(GO) test $(if $(BENCH_TAGS),-tags=$(BENCH_TAGS)) -run='^$$' -bench='$(BENCH)' -benchmem -count=$(BENCH_COUNT) ./... > $(ARTIFACTS)/bench.txt
	cat $(ARTIFACTS)/bench.txt

bench-compare:
	@test -n "$(BASELINE)" && test -f "$(BASELINE)" || { echo 'Set BASELINE to a saved benchmark report'; exit 2; }
	$(GO) run golang.org/x/perf/cmd/benchstat@$(BENCHSTAT_VERSION) "$(BASELINE)" $(ARTIFACTS)/bench.txt

profile-cpu profile-heap:
	@test -n "$(PKG)" || { echo 'Set PKG to a single benchmark package'; exit 2; }
	mkdir -p $(ARTIFACTS)
	$(GO) test $(if $(BENCH_TAGS),-tags=$(BENCH_TAGS)) -run='^$$' -bench='$(BENCH)' -o $(ARTIFACTS)/profile.test -outputdir=$(ARTIFACTS) $(if $(filter profile-cpu,$@),-cpuprofile=cpu.pprof,-memprofile=heap.pprof) $(PKG)

.PHONY: schema
schema:
	$(GO) run ./internal/config/schemagen > schemas/config.v1.schema.json

DOCKER ?= docker
TSTORM_PROMETHEUS_URL ?= http://127.0.0.1:9092

.PHONY: docker-build sandbox-prometheus-up sandbox-prometheus-down sandbox-prometheus-status test-prometheus

docker-build:
	$(DOCKER) build -t tstorm:dev .

sandbox-prometheus-up:
	$(DOCKER) compose --profile prometheus up -d --build

sandbox-prometheus-down:
	$(DOCKER) compose --profile prometheus down

sandbox-prometheus-status:
	$(DOCKER) compose --profile prometheus ps

test-prometheus:
	TSTORM_PROMETHEUS_URL="$(TSTORM_PROMETHEUS_URL)" $(GO) test -tags=e2e -count=1 -run=TestPrometheusStoresBothScrapeFormats ./internal/sandboxtest

TSTORM_VICTORIAMETRICS_URL ?= http://127.0.0.1:8428

.PHONY: sandbox-victoriametrics-up sandbox-victoriametrics-down test-victoriametrics

sandbox-victoriametrics-up:
	$(DOCKER) compose --profile victoriametrics up -d

sandbox-victoriametrics-down:
	$(DOCKER) compose --profile victoriametrics down

test-victoriametrics:
	TSTORM_VICTORIAMETRICS_URL="$(TSTORM_VICTORIAMETRICS_URL)" $(GO) test -tags=e2e -count=1 -run=TestVictoriaMetricsStores ./internal/sandboxtest

TSTORM_TEMPO_URL ?= http://127.0.0.1:3200
TSTORM_TEMPO_GRPC ?= 127.0.0.1:14317
TSTORM_TEMPO_HTTP ?= http://127.0.0.1:14318/v1/traces

.PHONY: sandbox-tempo-up sandbox-tempo-down test-tempo

sandbox-tempo-up:
	$(DOCKER) compose --profile tempo up -d

sandbox-tempo-down:
	$(DOCKER) compose --profile tempo down

test-tempo:
	TSTORM_TEMPO_URL="$(TSTORM_TEMPO_URL)" TSTORM_TEMPO_GRPC="$(TSTORM_TEMPO_GRPC)" TSTORM_TEMPO_HTTP="$(TSTORM_TEMPO_HTTP)" $(GO) test -tags=e2e -count=1 -run=TestTempoStoresGeneratedTraces ./internal/sandboxtest

TSTORM_VICTORIALOGS_URL ?= http://127.0.0.1:9428

.PHONY: sandbox-victorialogs-up sandbox-victorialogs-down test-victorialogs

sandbox-victorialogs-up:
	$(DOCKER) compose --profile victorialogs up -d

sandbox-victorialogs-down:
	$(DOCKER) compose --profile victorialogs down

test-victorialogs:
	TSTORM_VICTORIALOGS_URL="$(TSTORM_VICTORIALOGS_URL)" $(GO) test -tags=e2e -count=1 -run=TestVictoriaLogsStoresGeneratedRecords ./internal/sandboxtest

TSTORM_COLLECTOR_URL ?= http://127.0.0.1:4318
TSTORM_COLLECTOR_HEALTH ?= http://127.0.0.1:13133
TSTORM_VICTORIATRACES_URL ?= http://127.0.0.1:10428

.PHONY: sandbox-collector-up sandbox-collector-down test-collector

sandbox-collector-up:
	$(DOCKER) compose --profile collector up -d

sandbox-collector-down:
	$(DOCKER) compose --profile collector down

test-collector:
	TSTORM_COLLECTOR_URL="$(TSTORM_COLLECTOR_URL)" TSTORM_COLLECTOR_HEALTH="$(TSTORM_COLLECTOR_HEALTH)" TSTORM_VICTORIAMETRICS_URL="$(TSTORM_VICTORIAMETRICS_URL)" TSTORM_VICTORIALOGS_URL="$(TSTORM_VICTORIALOGS_URL)" TSTORM_TEMPO_URL="$(TSTORM_TEMPO_URL)" TSTORM_VICTORIATRACES_URL="$(TSTORM_VICTORIATRACES_URL)" $(GO) test -tags=e2e -count=1 -run=TestCollectorRoutesGeneratedTelemetry ./internal/sandboxtest

.PHONY: sandbox-up sandbox-wait sandbox-down sandbox-status sandbox-logs sandbox-reset demo-metrics demo-logs demo-traces demo-mixed

sandbox-up:
	$(DOCKER) compose --profile core up -d --build
	@sh deployments/sandbox/wait-ready.sh $(DOCKER)

sandbox-wait:
	@sh deployments/sandbox/wait-ready.sh $(DOCKER)

sandbox-down:
	$(DOCKER) compose --profile core --profile loadgen down

sandbox-status:
	$(DOCKER) compose --profile core --profile loadgen ps

sandbox-logs:
	$(DOCKER) compose --profile core --profile loadgen logs

sandbox-reset:
	$(DOCKER) compose --profile core --profile loadgen down --volumes

demo-metrics: build
	$(BIN) run metrics --config configs/examples/remote-write.yaml

demo-logs: build
	$(BIN) run logs --config configs/examples/logs-victorialogs.yaml

demo-traces: build
	$(BIN) run traces --config configs/examples/traces-tempo.yaml --duration 5s

demo-mixed: build
	$(BIN) run mixed --config configs/examples/mixed-collector.yaml

.PHONY: sandbox-victoriatraces-up sandbox-victoriatraces-down test-victoriatraces

sandbox-victoriatraces-up:
	$(DOCKER) compose --profile victoriatraces up -d

sandbox-victoriatraces-down:
	$(DOCKER) compose --profile victoriatraces down

test-victoriatraces:
	TSTORM_VICTORIATRACES_URL="$(TSTORM_VICTORIATRACES_URL)" $(GO) test -tags=e2e -count=1 -run=TestVictoriaTracesStoresGeneratedTraces ./internal/sandboxtest

TSTORM_TOXIPROXY_URL ?= http://127.0.0.1:8474
TSTORM_TOXIPROXY_LOGS_URL ?= http://127.0.0.1:19428

.PHONY: sandbox-faults-up sandbox-faults-down test-faults

sandbox-faults-up:
	$(DOCKER) compose --profile faults up -d

sandbox-faults-down:
	$(DOCKER) compose --profile faults down

test-faults:
	TSTORM_TOXIPROXY_URL="$(TSTORM_TOXIPROXY_URL)" TSTORM_TOXIPROXY_LOGS_URL="$(TSTORM_TOXIPROXY_LOGS_URL)" $(GO) test -tags=e2e -count=1 -run=TestProxyFailureBoundsRetries ./internal/sandboxtest

.PHONY: trace-soak-local
trace-soak-local: build
	sh deployments/sandbox/trace-soak.sh "$(BIN)"
