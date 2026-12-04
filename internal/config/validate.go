package config

import (
	"fmt"
	"maps"
	"math"
	"net"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"tstorm/internal/telemetry/logs"
)

// Validate checks scenario semantics before the runner allocates resources or opens sockets.
func Validate(cfg Scenario) error {
	switch {
	case cfg.APIVersion != APIVersion:
		return invalid("apiVersion", "must be "+APIVersion)
	case cfg.Kind != Kind:
		return invalid("kind", "must be "+Kind)
	case strings.TrimSpace(cfg.Metadata.Name) == "":
		return invalid("metadata.name", "is required")
	case cfg.Runtime.Duration <= 0 || cfg.Runtime.ShutdownTimeout <= 0:
		return invalid("runtime", "duration and shutdown_timeout must be positive")
	case cfg.Runtime.Workers <= 0 || cfg.Runtime.GOMAXPROCS < 0:
		return invalid("runtime", "workers must be positive and gomaxprocs nonnegative")
	case cfg.Runtime.TraceReplicas < 0 || cfg.Runtime.TraceProgress < 0:
		return invalid("runtime", "trace replica count and progress interval must be nonnegative")
	case cfg.Runtime.Limits.MaxActiveSeries <= 0:
		return invalid("runtime.limits.max_active_series", "must be positive")
	case cfg.Scheduler.Resolution <= 0 || cfg.Scheduler.MaxCatchupBurst <= 0:
		return invalid("scheduler", "resolution and max_catchup_burst must be positive")
	case !oneOf(cfg.Scheduler.Mode, "open_loop", "closed_loop"):
		return invalid("scheduler.mode", "expected open_loop or closed_loop")
	case !overloadPolicy(cfg.Scheduler.OverloadPolicy):
		return invalid("scheduler.overload_policy", "unknown policy")
	case !oneOf(cfg.Compatibility.UnsupportedFeature, "error", "drop", "convert"):
		return invalid("compatibility.unsupported_feature", "unknown policy")
	case cfg.Transport.Timeout <= 0 || cfg.Transport.MaxInFlight <= 0 || cfg.Transport.Keepalive < 0:
		return invalid("transport", "timeout and max_in_flight must be positive; keepalive must be nonnegative")
	case !oneOf(cfg.Observability.Logging.Level, "debug", "info", "warn", "error"):
		return invalid("observability.logging.level", "unknown level")
	case !oneOf(cfg.Observability.Logging.Format, "text", "json"):
		return invalid("observability.logging.format", "expected text or json")
	case cfg.Report.Enabled && (cfg.Report.Interval <= 0 || cfg.Report.Format != "json"):
		return invalid("report", "enabled reports require a positive interval and json format")
	}
	checks := cfg.Runtime.TraceChecks
	for _, ratio := range []*float64{checks.MaxDroppedRatio, checks.MaxUnconfirmedRatio} {
		if ratio != nil && !probability(*ratio) {
			return invalid("runtime.trace_checks", "ratios must be in [0,1]")
		}
	}
	if checks.MinGeneratedRate != nil && !nonnegative(*checks.MinGeneratedRate) {
		return invalid("runtime.trace_checks", "minimum generated rate must be finite and nonnegative")
	}
	if err := validateLimits(cfg.Runtime.Limits); err != nil {
		return err
	}
	if err := validateRetry(cfg.Transport.Retry); err != nil {
		return err
	}
	if err := validateProfiles(cfg); err != nil {
		return err
	}
	for _, name := range slices.Sorted(maps.Keys(cfg.Generators)) {
		if err := validateGenerator("generators."+name, cfg.Generators[name], cfg.Runtime.Limits.MaxActiveSeries); err != nil {
			return err
		}
	}
	for _, name := range slices.Sorted(maps.Keys(cfg.Exporters)) {
		if err := validateExporter("exporters."+name, cfg.Exporters[name]); err != nil {
			return err
		}
	}
	return validatePipelines(cfg)
}

func invalid(path, message string) error { return fmt.Errorf("%s: %s", path, message) }

func oneOf(value string, choices ...string) bool { return slices.Contains(choices, value) }

func overloadPolicy(value string) bool {
	return oneOf(value, "block", "drop_newest", "drop_oldest", "fail")
}

func validateLimits(limits Limits) error {
	for _, entry := range []struct{ field, value string }{
		{"memory_soft_limit", limits.MemorySoftLimit},
		{"max_queue_bytes", limits.MaxQueueBytes},
		{"max_payload_bytes", limits.MaxPayloadBytes},
	} {
		if _, ok := parseBytes(entry.value); !ok {
			return invalid("runtime.limits."+entry.field, "expected positive byte size")
		}
	}
	return nil
}

var byteSize = regexp.MustCompile("^([0-9]+)(B|KiB|MiB|GiB|TiB)?$")

// ByteSize reads the same positive byte-size syntax used by scenario limits.
func ByteSize(value string) (int64, error) {
	bytes, ok := parseBytes(value)
	if !ok {
		return 0, fmt.Errorf("invalid byte size")
	}
	return bytes, nil
}

func parseBytes(value string) (int64, bool) {
	parts := byteSize.FindStringSubmatch(value)
	if parts == nil {
		return 0, false
	}
	count, err := strconv.ParseUint(parts[1], 10, 64)
	shift := map[string]uint{"KiB": 10, "MiB": 20, "GiB": 30, "TiB": 40}[parts[2]]
	if err != nil || count == 0 || count > math.MaxInt64>>shift {
		return 0, false
	}
	return int64(count << shift), true
}

func validateRetry(retry Retry) error {
	if retry.Enabled && (retry.MaxAttempts <= 0 || retry.InitialBackoff <= 0 ||
		retry.MaxBackoff < retry.InitialBackoff || !probability(retry.Jitter)) {
		return invalid("transport.retry", "invalid attempts, backoff or jitter")
	}
	return nil
}

func probability(value float64) bool { return value >= 0 && value <= 1 }
func nonnegative(value float64) bool { return value >= 0 && !math.IsInf(value, 0) }

func validateProfiles(cfg Scenario) error {
	for _, name := range slices.Sorted(maps.Keys(cfg.Profiles)) {
		if err := validateProfile("profiles."+name, cfg.Profiles[name]); err != nil {
			return err
		}
		for i, stage := range cfg.Profiles[name].Stages {
			if _, ok := cfg.Profiles[stage.Profile]; !ok {
				return invalid(fmt.Sprintf("profiles.%s.stages[%d].profile", name, i), "unknown profile")
			}
		}
	}
	_, err := BuildProfiles(cfg)
	return err
}

func validateProfile(path string, p Profile) error {
	for _, value := range []float64{p.Rate, p.Start, p.End, p.Step, p.Max, p.Min, p.Baseline, p.Peak, p.Amplitude} {
		if !nonnegative(value) {
			return invalid(path, "rates must be finite and nonnegative")
		}
	}
	if p.Type != "composite" && len(p.Stages) > 0 {
		return invalid(path+".stages", "requires composite profile")
	}
	valid := false
	switch p.Type {
	case "constant":
		valid = true
	case "ramp":
		valid = p.Duration > 0
	case "staircase":
		valid = p.Interval > 0 && p.Step > 0 && p.Max >= p.Start
	case "spike":
		valid = p.SpikeDuration > 0 && p.SpikeDuration <= p.Interval && p.Peak >= p.Baseline
	case "sine":
		valid = p.Period > 0 && p.Amplitude <= p.Baseline && !math.IsInf(p.Phase, 0) && !math.IsNaN(p.Phase)
	case "random":
		valid = p.Interval > 0 && p.Max >= p.Min && oneOf(p.Distribution, "", "uniform")
	case "soak":
		valid = p.Warmup >= 0 && p.Steady > 0 && p.Cooldown >= 0
	case "composite":
		valid = len(p.Stages) > 0 && p.Repeat >= 0
		for _, stage := range p.Stages {
			valid = valid && stage.Duration > 0 && stage.Profile != ""
		}
	default:
		return invalid(path+".type", "unknown profile type")
	}
	if !valid {
		return invalid(path, "invalid parameters for "+p.Type+" profile")
	}
	return nil
}

func validateGenerator(path string, g Generator, maxSeries int) error {
	if !oneOf(g.Type, "prometheus", "synthetic") {
		return invalid(path+".type", "unknown generator type")
	}
	if g.Cardinality.ActiveSeries < 0 || g.Cardinality.ActiveSeries > maxSeries || !nonnegative(g.Cardinality.ChurnPerSecond) {
		return invalid(path+".cardinality", "invalid active series or churn")
	}
	for _, name := range slices.Sorted(maps.Keys(g.Labels)) {
		if !envName.MatchString(name) || strings.HasPrefix(name, "__") || oneOf(name, "le", "quantile") {
			return invalid(path+".labels."+name, "invalid or reserved label name")
		}
		if g.Labels[name].Cardinality <= 0 {
			return invalid(path+".labels."+name+".cardinality", "must be positive")
		}
	}
	if !probability(g.ExemplarRatio) || !probability(g.ErrorRate) || !probability(g.Stacktrace.Probability) || !probability(g.Links.Probability) {
		return invalid(path, "probabilities must be in [0,1]")
	}
	size := g.MessageSize
	if _, err := logs.NewMessageSizer(size.Distribution, size.MinBytes, size.MaxBytes, size.MeanBytes, size.MedianBytes); err != nil {
		return invalid(path+".message_size", err.Error())
	}
	if g.Multiline.MaxLines < 0 || g.Stacktrace.MinFrames < 0 || g.Stacktrace.MaxFrames < g.Stacktrace.MinFrames ||
		g.Stacktrace.NestedCauses < 0 || g.Attributes.MinCount < 0 || g.Attributes.MaxCount < g.Attributes.MinCount {
		return invalid(path, "invalid message bounds")
	}
	if g.Events.MinCount < 0 || g.Events.MaxCount < g.Events.MinCount || g.Events.MaxCount > 16 {
		return invalid(path+".events", "expected 0 <= min_count <= max_count <= 16")
	}
	t := g.Topology
	if t.Type != "" && (!oneOf(t.Type, "chain", "fanout", "balanced_tree", "random_tree", "fixed") ||
		t.MinDepth <= 0 || t.MaxDepth < t.MinDepth || t.MinSpans <= 0 || t.MaxSpans < t.MinSpans || t.MaxChildren <= 0) {
		return invalid(path+".topology", "invalid topology or bounds")
	}
	if len(g.Severity) != 0 {
		if _, err := logs.NewSeverities(g.Severity); err != nil {
			return invalid(path+".severity", err.Error())
		}
	}
	for i, style := range g.Styles {
		if style.Name == "" || !nonnegative(style.Weight) {
			return invalid(fmt.Sprintf("%s.styles[%d]", path, i), "invalid style name or weight")
		}
	}
	for i, provider := range g.Providers {
		if provider.Type == "" || !nonnegative(provider.Weight) {
			return invalid(fmt.Sprintf("%s.providers[%d]", path, i), "invalid provider type or weight")
		}
	}
	return nil
}

func validateExporter(path string, e Exporter) error {
	switch e.Type {
	case "discard", "stdout", "scrape":
	case "file":
		if strings.TrimSpace(e.Path) == "" {
			return invalid(path+".path", "is required for file exporter")
		}
	case "otlp_grpc", "syslog_tcp", "syslog_udp":
		host, port, err := net.SplitHostPort(e.Endpoint)
		number, parseErr := strconv.ParseUint(port, 10, 16)
		if err != nil || parseErr != nil || host == "" || number == 0 || strings.ContainsAny(host, "/@?# \t\r\n") {
			return invalid(path+".endpoint", "expected host:port")
		}
		if e.Type != "otlp_grpc" && (e.Auth != nil || e.TLS != nil) {
			return invalid(path, "syslog socket exporter supports plain transport without credentials")
		}
	case "otlp_http", "prometheus_remote_write", "victoria_logs_jsonline", "victoria_metrics_jsonline", "loki", "elasticsearch":
		endpoint, err := url.Parse(e.Endpoint)
		if err != nil || endpoint.Hostname() == "" || !oneOf(endpoint.Scheme, "http", "https") || endpoint.User != nil || endpoint.Fragment != "" {
			return invalid(path+".endpoint", "expected an absolute HTTP(S) URL without user info or fragment")
		}
		if e.Auth != nil && endpoint.Scheme != "https" {
			return invalid(path+".auth", "credentials require HTTPS")
		}
		if e.TLS != nil && e.TLS.Enabled != (endpoint.Scheme == "https") {
			return invalid(path+".tls.enabled", "must match the endpoint scheme")
		}
	default:
		return invalid(path+".type", "unknown exporter type")
	}
	if e.Auth != nil {
		if e.Auth.TokenEnv == "" || e.Auth.Token() == "" {
			return invalid(path+".auth.token_env", "requires a resolved secret reference")
		}
		if e.Type == "otlp_grpc" && e.TLS != nil && !e.TLS.Enabled {
			return invalid(path+".auth", "credentials require TLS")
		}
		if oneOf(e.Type, "discard", "stdout", "file", "scrape") {
			return invalid(path+".auth", "unsupported for local exporter")
		}
	}
	if e.TLS != nil && !e.TLS.Enabled && (e.TLS.InsecureSkipVerify || e.TLS.CAFile != "") {
		return invalid(path+".tls", "verification settings require TLS")
	}
	return nil
}

func validatePipelines(cfg Scenario) error {
	if len(cfg.Pipelines) == 0 {
		return invalid("pipelines", "at least one pipeline is required")
	}
	names := make(map[string]bool, len(cfg.Pipelines))
	globalQueue, _ := parseBytes(cfg.Runtime.Limits.MaxQueueBytes)
	globalPayload, _ := parseBytes(cfg.Runtime.Limits.MaxPayloadBytes)
	for i, p := range cfg.Pipelines {
		path := fmt.Sprintf("pipelines[%d]", i)
		if strings.TrimSpace(p.Name) == "" || names[p.Name] {
			return invalid(path+".name", "must be nonempty and unique")
		}
		names[p.Name] = true
		switch p.Signal {
		case "metrics":
			if p.RateUnit != "samples_per_second" {
				return invalid(path+".rate_unit", "metrics require samples_per_second")
			}
		case "logs":
			if p.RateUnit != "records_per_second" {
				return invalid(path+".rate_unit", "logs require records_per_second")
			}
		case "traces":
			if !oneOf(p.RateUnit, "traces_per_second", "spans_per_second") {
				return invalid(path+".rate_unit", "traces require traces_per_second or spans_per_second")
			}
		default:
			return invalid(path+".signal", "unknown signal")
		}
		g, ok := cfg.Generators[p.Generator]
		if !ok {
			return invalid(path+".generator", "unknown generator")
		}
		if (p.Signal == "metrics") != (g.Type == "prometheus") ||
			(p.Signal != "logs" && (len(g.Styles) > 0 || len(g.Severity) > 0 || g.MessageSize != (MessageSize{}))) ||
			(p.Signal != "traces" && (g.Topology.Type != "" || len(g.Providers) > 0 || g.Events != (Attributes{}) || g.Links != (TraceLinks{}))) {
			return invalid(path+".generator", "generator is incompatible with signal")
		}
		if _, ok := cfg.Profiles[p.Profile]; !ok {
			return invalid(path+".profile", "unknown profile")
		}
		if p.Workers != nil && *p.Workers <= 0 {
			return invalid(path+".workers", "must be positive")
		}
		batchBytes, ok := parseBytes(p.Batch.MaxBytes)
		if !ok || batchBytes > globalPayload || p.Batch.MaxItems <= 0 || p.Batch.FlushInterval <= 0 {
			return invalid(path+".batch", "invalid limits or flush interval")
		}
		queueBytes, ok := parseBytes(p.Queue.MaxBytes)
		if !ok || queueBytes > globalQueue || p.Queue.Capacity <= 0 || !overloadPolicy(p.Queue.Policy) {
			return invalid(path+".queue", "invalid limits or overload policy")
		}
		if err := validatePipelineExporters(path, p, cfg.Exporters); err != nil {
			return err
		}
	}
	return nil
}

func validatePipelineExporters(path string, p Pipeline, exporters map[string]Exporter) error {
	if len(p.Exporters) == 0 {
		return invalid(path+".exporters", "at least one exporter is required")
	}
	names := make(map[string]bool, len(p.Exporters))
	for i, name := range p.Exporters {
		e, ok := exporters[name]
		field := fmt.Sprintf("%s.exporters[%d]", path, i)
		if !ok || names[name] {
			return invalid(field, "unknown or duplicate exporter")
		}
		names[name] = true
		switch {
		case oneOf(e.Type, "scrape", "prometheus_remote_write", "victoria_metrics_jsonline") && p.Signal != "metrics":
			return invalid(field, "exporter requires metrics")
		case oneOf(e.Type, "victoria_logs_jsonline", "loki", "elasticsearch") && p.Signal != "logs":
			return invalid(field, "exporter requires logs")
		}
	}
	return nil
}
