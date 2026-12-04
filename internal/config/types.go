package config

import "time"

const (
	APIVersion = "tstorm/v1"
	Kind       = "Scenario"
)

type Scenario struct {
	APIVersion    string               `yaml:"apiVersion" json:"apiVersion"`
	Kind          string               `yaml:"kind" json:"kind"`
	Metadata      Metadata             `yaml:"metadata,omitempty" json:"metadata,omitempty"`
	Runtime       Runtime              `yaml:"runtime,omitempty" json:"runtime,omitempty"`
	Scheduler     Scheduler            `yaml:"scheduler,omitempty" json:"scheduler,omitempty"`
	Faker         Faker                `yaml:"faker,omitempty" json:"faker,omitempty"`
	Compatibility Compatibility        `yaml:"compatibility,omitempty" json:"compatibility,omitempty"`
	Profiles      map[string]Profile   `yaml:"profiles,omitempty" json:"profiles,omitempty"`
	Generators    map[string]Generator `yaml:"generators,omitempty" json:"generators,omitempty"`
	Exporters     map[string]Exporter  `yaml:"exporters,omitempty" json:"exporters,omitempty"`
	Pipelines     []Pipeline           `yaml:"pipelines,omitempty" json:"pipelines,omitempty"`
	Transport     Transport            `yaml:"transport,omitempty" json:"transport,omitempty"`
	Observability Observability        `yaml:"observability,omitempty" json:"observability,omitempty"`
	Report        Report               `yaml:"report,omitempty" json:"report,omitempty"`
}
type Metadata struct {
	Name        string `yaml:"name,omitempty" json:"name,omitempty"`
	Description string `yaml:"description,omitempty" json:"description,omitempty"`
}
type Runtime struct {
	TraceNamespace  string        `yaml:"trace_namespace,omitempty" json:"trace_namespace,omitempty"`
	Duration        time.Duration `yaml:"duration,omitempty" json:"duration,omitempty"`
	Seed            int64         `yaml:"seed" json:"seed"`
	Workers         int           `yaml:"workers,omitempty" json:"workers,omitempty"`
	GOMAXPROCS      int           `yaml:"gomaxprocs,omitempty" json:"gomaxprocs,omitempty"`
	ShutdownTimeout time.Duration `yaml:"shutdown_timeout,omitempty" json:"shutdown_timeout,omitempty"`
	Limits          Limits        `yaml:"limits,omitempty" json:"limits,omitempty"`
	TraceReplicas   int           `yaml:"trace_replicas,omitempty" json:"trace_replicas,omitempty"`
	TraceProgress   time.Duration `yaml:"trace_progress_interval,omitempty" json:"trace_progress_interval,omitempty"`
	TraceChecks     TraceChecks   `yaml:"trace_checks,omitempty" json:"trace_checks,omitempty"`
}
type TraceChecks struct {
	MaxDroppedRatio     *float64 `yaml:"max_dropped_ratio,omitempty" json:"max_dropped_ratio,omitempty"`
	MaxUnconfirmedRatio *float64 `yaml:"max_unconfirmed_ratio,omitempty" json:"max_unconfirmed_ratio,omitempty"`
	MinGeneratedRate    *float64 `yaml:"min_generated_traces_per_second,omitempty" json:"min_generated_traces_per_second,omitempty"`
}

type Limits struct {
	MemorySoftLimit string `yaml:"memory_soft_limit,omitempty" json:"memory_soft_limit,omitempty"`
	MaxQueueBytes   string `yaml:"max_queue_bytes,omitempty" json:"max_queue_bytes,omitempty"`
	MaxActiveSeries int    `yaml:"max_active_series,omitempty" json:"max_active_series,omitempty"`
	MaxPayloadBytes string `yaml:"max_payload_bytes,omitempty" json:"max_payload_bytes,omitempty"`
}
type Scheduler struct {
	Mode            string        `yaml:"mode,omitempty" json:"mode,omitempty"`
	Resolution      time.Duration `yaml:"resolution,omitempty" json:"resolution,omitempty"`
	MaxCatchupBurst int           `yaml:"max_catchup_burst,omitempty" json:"max_catchup_burst,omitempty"`
	OverloadPolicy  string        `yaml:"overload_policy,omitempty" json:"overload_policy,omitempty"`
}
type Faker struct {
	Mode   string `yaml:"mode,omitempty" json:"mode,omitempty"`
	Locale string `yaml:"locale,omitempty" json:"locale,omitempty"`
}
type Compatibility struct {
	UnsupportedFeature string `yaml:"unsupported_feature,omitempty" json:"unsupported_feature,omitempty"`
}
type Profile struct {
	Type          string        `yaml:"type,omitempty" json:"type,omitempty"`
	Rate          float64       `yaml:"rate,omitempty" json:"rate,omitempty"`
	Start         float64       `yaml:"start,omitempty" json:"start,omitempty"`
	End           float64       `yaml:"end,omitempty" json:"end,omitempty"`
	Step          float64       `yaml:"step,omitempty" json:"step,omitempty"`
	Max           float64       `yaml:"max,omitempty" json:"max,omitempty"`
	Min           float64       `yaml:"min,omitempty" json:"min,omitempty"`
	Baseline      float64       `yaml:"baseline,omitempty" json:"baseline,omitempty"`
	Peak          float64       `yaml:"peak,omitempty" json:"peak,omitempty"`
	Amplitude     float64       `yaml:"amplitude,omitempty" json:"amplitude,omitempty"`
	Phase         float64       `yaml:"phase,omitempty" json:"phase,omitempty"`
	Interval      time.Duration `yaml:"interval,omitempty" json:"interval,omitempty"`
	SpikeDuration time.Duration `yaml:"spike_duration,omitempty" json:"spike_duration,omitempty"`
	Period        time.Duration `yaml:"period,omitempty" json:"period,omitempty"`
	Duration      time.Duration `yaml:"duration,omitempty" json:"duration,omitempty"`
	Warmup        time.Duration `yaml:"warmup,omitempty" json:"warmup,omitempty"`
	Steady        time.Duration `yaml:"steady,omitempty" json:"steady,omitempty"`
	Cooldown      time.Duration `yaml:"cooldown,omitempty" json:"cooldown,omitempty"`
	Distribution  string        `yaml:"distribution,omitempty" json:"distribution,omitempty"`
	Repeat        int           `yaml:"repeat,omitempty" json:"repeat,omitempty"`
	Stages        []Stage       `yaml:"stages,omitempty" json:"stages,omitempty"`
}
type Stage struct {
	Duration time.Duration `yaml:"duration,omitempty" json:"duration,omitempty"`
	Profile  string        `yaml:"profile,omitempty" json:"profile,omitempty"`
}
type Generator struct {
	Type          string             `yaml:"type,omitempty" json:"type,omitempty"`
	Presets       []string           `yaml:"presets,omitempty" json:"presets,omitempty"`
	Cardinality   Cardinality        `yaml:"cardinality,omitempty" json:"cardinality,omitempty"`
	MetricTypes   map[string]float64 `yaml:"metric_types,omitempty" json:"metric_types,omitempty"`
	Labels        map[string]Label   `yaml:"labels,omitempty" json:"labels,omitempty"`
	ExemplarRatio float64            `yaml:"exemplar_ratio,omitempty" json:"exemplar_ratio,omitempty"`
	Styles        []Style            `yaml:"styles,omitempty" json:"styles,omitempty"`
	Severity      map[string]float64 `yaml:"severity,omitempty" json:"severity,omitempty"`
	MessageSize   MessageSize        `yaml:"message_size,omitempty" json:"message_size,omitempty"`
	Stacktrace    Stacktrace         `yaml:"stacktrace,omitempty" json:"stacktrace,omitempty"`
	Attributes    Attributes         `yaml:"attributes,omitempty" json:"attributes,omitempty"`
	Multiline     Multiline          `yaml:"multiline,omitempty" json:"multiline,omitempty"`
	Topology      Topology           `yaml:"topology,omitempty" json:"topology,omitempty"`
	Providers     []Provider         `yaml:"providers,omitempty" json:"providers,omitempty"`
	Events        Attributes         `yaml:"events,omitempty" json:"events,omitempty"`
	Links         TraceLinks         `yaml:"links,omitempty" json:"links,omitempty"`
	ErrorRate     float64            `yaml:"error_rate,omitempty" json:"error_rate,omitempty"`
}
type Cardinality struct {
	ActiveSeries   int     `yaml:"active_series,omitempty" json:"active_series,omitempty"`
	ChurnPerSecond float64 `yaml:"churn_per_second,omitempty" json:"churn_per_second,omitempty"`
}
type Label struct {
	Cardinality int `yaml:"cardinality,omitempty" json:"cardinality,omitempty"`
}
type Style struct {
	Name   string  `yaml:"name,omitempty" json:"name,omitempty"`
	Weight float64 `yaml:"weight,omitempty" json:"weight,omitempty"`
}
type MessageSize struct {
	Distribution string `yaml:"distribution,omitempty" json:"distribution,omitempty"`
	MinBytes     int    `yaml:"min_bytes,omitempty" json:"min_bytes,omitempty"`
	MaxBytes     int    `yaml:"max_bytes,omitempty" json:"max_bytes,omitempty"`
	MeanBytes    int    `yaml:"mean_bytes,omitempty" json:"mean_bytes,omitempty"`
	MedianBytes  int    `yaml:"median_bytes,omitempty" json:"median_bytes,omitempty"`
}
type TraceLinks struct {
	Probability float64 `yaml:"probability,omitempty" json:"probability,omitempty"`
}

type Stacktrace struct {
	Probability  float64 `yaml:"probability,omitempty" json:"probability,omitempty"`
	MinFrames    int     `yaml:"min_frames,omitempty" json:"min_frames,omitempty"`
	MaxFrames    int     `yaml:"max_frames,omitempty" json:"max_frames,omitempty"`
	NestedCauses int     `yaml:"nested_causes,omitempty" json:"nested_causes,omitempty"`
}
type Attributes struct {
	MinCount int `yaml:"min_count,omitempty" json:"min_count,omitempty"`
	MaxCount int `yaml:"max_count,omitempty" json:"max_count,omitempty"`
}
type Multiline struct {
	Enabled  bool `yaml:"enabled,omitempty" json:"enabled,omitempty"`
	MaxLines int  `yaml:"max_lines,omitempty" json:"max_lines,omitempty"`
}
type Topology struct {
	Type        string `yaml:"type,omitempty" json:"type,omitempty"`
	MinDepth    int    `yaml:"min_depth,omitempty" json:"min_depth,omitempty"`
	MaxDepth    int    `yaml:"max_depth,omitempty" json:"max_depth,omitempty"`
	MinSpans    int    `yaml:"min_spans,omitempty" json:"min_spans,omitempty"`
	MaxSpans    int    `yaml:"max_spans,omitempty" json:"max_spans,omitempty"`
	MaxChildren int    `yaml:"max_children,omitempty" json:"max_children,omitempty"`
}
type Provider struct {
	Type   string  `yaml:"type,omitempty" json:"type,omitempty"`
	Weight float64 `yaml:"weight,omitempty" json:"weight,omitempty"`
}
type Exporter struct {
	Type        string `yaml:"type,omitempty" json:"type,omitempty"`
	Version     string `yaml:"version,omitempty" json:"version,omitempty"`
	Endpoint    string `yaml:"endpoint,omitempty" json:"endpoint,omitempty"`
	Path        string `yaml:"path,omitempty" json:"path,omitempty"`
	Encoding    string `yaml:"encoding,omitempty" json:"encoding,omitempty"`
	Compression string `yaml:"compression,omitempty" json:"compression,omitempty"`
	TLS         *TLS   `yaml:"tls,omitempty" json:"tls,omitempty"`
	Auth        *Auth  `yaml:"auth,omitempty" json:"auth,omitempty"`
}
type TLS struct {
	Enabled            bool   `yaml:"enabled,omitempty" json:"enabled,omitempty"`
	InsecureSkipVerify bool   `yaml:"insecure_skip_verify,omitempty" json:"insecure_skip_verify,omitempty"`
	CAFile             string `yaml:"ca_file,omitempty" json:"ca_file,omitempty"`
}
type Auth struct {
	TokenEnv string `yaml:"token_env,omitempty" json:"token_env,omitempty"`
	token    string `yaml:"-" json:"-"`
}
type Pipeline struct {
	Name      string   `yaml:"name,omitempty" json:"name,omitempty"`
	Signal    string   `yaml:"signal,omitempty" json:"signal,omitempty"`
	Generator string   `yaml:"generator,omitempty" json:"generator,omitempty"`
	Profile   string   `yaml:"profile,omitempty" json:"profile,omitempty"`
	RateUnit  string   `yaml:"rate_unit,omitempty" json:"rate_unit,omitempty"`
	Workers   *int     `yaml:"workers,omitempty" json:"workers,omitempty"`
	Batch     Batch    `yaml:"batch,omitempty" json:"batch,omitempty"`
	Queue     Queue    `yaml:"queue,omitempty" json:"queue,omitempty"`
	Fanout    Fanout   `yaml:"fanout,omitempty" json:"fanout,omitempty"`
	Exporters []string `yaml:"exporters,omitempty" json:"exporters,omitempty"`
}
type Batch struct {
	MaxItems      int           `yaml:"max_items,omitempty" json:"max_items,omitempty"`
	MaxBytes      string        `yaml:"max_bytes,omitempty" json:"max_bytes,omitempty"`
	FlushInterval time.Duration `yaml:"flush_interval,omitempty" json:"flush_interval,omitempty"`
}
type Queue struct {
	Capacity int    `yaml:"capacity,omitempty" json:"capacity,omitempty"`
	MaxBytes string `yaml:"max_bytes,omitempty" json:"max_bytes,omitempty"`
	Policy   string `yaml:"policy,omitempty" json:"policy,omitempty"`
}
type Fanout struct {
	Mode               string `yaml:"mode,omitempty" json:"mode,omitempty"`
	SlowExporterPolicy string `yaml:"slow_exporter_policy,omitempty" json:"slow_exporter_policy,omitempty"`
}
type Transport struct {
	Timeout     time.Duration `yaml:"timeout,omitempty" json:"timeout,omitempty"`
	MaxInFlight int           `yaml:"max_in_flight,omitempty" json:"max_in_flight,omitempty"`
	Keepalive   time.Duration `yaml:"keepalive" json:"keepalive,omitempty"`
	Retry       Retry         `yaml:"retry,omitempty" json:"retry,omitempty"`
}
type Retry struct {
	Enabled        bool          `yaml:"enabled,omitempty" json:"enabled,omitempty"`
	MaxAttempts    int           `yaml:"max_attempts,omitempty" json:"max_attempts,omitempty"`
	InitialBackoff time.Duration `yaml:"initial_backoff,omitempty" json:"initial_backoff,omitempty"`
	MaxBackoff     time.Duration `yaml:"max_backoff,omitempty" json:"max_backoff,omitempty"`
	Jitter         float64       `yaml:"jitter" json:"jitter,omitempty"`
	RetryUnknown   bool          `yaml:"retry_unknown,omitempty" json:"retry_unknown,omitempty"`
}
type Observability struct {
	Metrics Server  `yaml:"metrics,omitempty" json:"metrics,omitempty"`
	Health  Server  `yaml:"health,omitempty" json:"health,omitempty"`
	Pprof   Server  `yaml:"pprof,omitempty" json:"pprof,omitempty"`
	Logging Logging `yaml:"logging,omitempty" json:"logging,omitempty"`
}
type Server struct {
	Enabled bool   `yaml:"enabled,omitempty" json:"enabled,omitempty"`
	Listen  string `yaml:"listen,omitempty" json:"listen,omitempty"`
	Path    string `yaml:"path,omitempty" json:"path,omitempty"`
}
type Logging struct {
	Level  string `yaml:"level,omitempty" json:"level,omitempty"`
	Format string `yaml:"format,omitempty" json:"format,omitempty"`
}
type Report struct {
	Enabled  bool          `yaml:"enabled,omitempty" json:"enabled,omitempty"`
	Interval time.Duration `yaml:"interval,omitempty" json:"interval,omitempty"`
	Format   string        `yaml:"format,omitempty" json:"format,omitempty"`
	Output   string        `yaml:"output,omitempty" json:"output,omitempty"`
}
