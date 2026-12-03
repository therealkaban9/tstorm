package config

import "time"

const (
	APIVersion = "tstorm/v1"
	Kind       = "Scenario"
)

type Scenario struct {
	APIVersion    string               `yaml:"apiVersion" json:"apiVersion"`
	Kind          string               `yaml:"kind" json:"kind"`
	Metadata      Metadata             `yaml:"metadata" json:"metadata"`
	Runtime       Runtime              `yaml:"runtime" json:"runtime"`
	Scheduler     Scheduler            `yaml:"scheduler" json:"scheduler"`
	Faker         Faker                `yaml:"faker" json:"faker"`
	Compatibility Compatibility        `yaml:"compatibility" json:"compatibility"`
	Profiles      map[string]Profile   `yaml:"profiles" json:"profiles"`
	Generators    map[string]Generator `yaml:"generators" json:"generators"`
	Exporters     map[string]Exporter  `yaml:"exporters" json:"exporters"`
	Pipelines     []Pipeline           `yaml:"pipelines" json:"pipelines"`
	Transport     Transport            `yaml:"transport" json:"transport"`
	Observability Observability        `yaml:"observability" json:"observability"`
	Report        Report               `yaml:"report" json:"report"`
}
type Metadata struct {
	Name        string `yaml:"name" json:"name"`
	Description string `yaml:"description" json:"description"`
}
type Runtime struct {
	Duration        time.Duration `yaml:"duration" json:"duration"`
	Seed            int64         `yaml:"seed" json:"seed"`
	Workers         int           `yaml:"workers" json:"workers"`
	GOMAXPROCS      int           `yaml:"gomaxprocs" json:"gomaxprocs"`
	ShutdownTimeout time.Duration `yaml:"shutdown_timeout" json:"shutdown_timeout"`
	Limits          Limits        `yaml:"limits" json:"limits"`
}
type Limits struct {
	MemorySoftLimit string `yaml:"memory_soft_limit" json:"memory_soft_limit"`
	MaxQueueBytes   string `yaml:"max_queue_bytes" json:"max_queue_bytes"`
	MaxActiveSeries int    `yaml:"max_active_series" json:"max_active_series"`
	MaxPayloadBytes string `yaml:"max_payload_bytes" json:"max_payload_bytes"`
}
type Scheduler struct {
	Mode            string        `yaml:"mode" json:"mode"`
	Resolution      time.Duration `yaml:"resolution" json:"resolution"`
	MaxCatchupBurst int           `yaml:"max_catchup_burst" json:"max_catchup_burst"`
	OverloadPolicy  string        `yaml:"overload_policy" json:"overload_policy"`
}
type Faker struct {
	Mode   string `yaml:"mode" json:"mode"`
	Locale string `yaml:"locale" json:"locale"`
}
type Compatibility struct {
	UnsupportedFeature string `yaml:"unsupported_feature" json:"unsupported_feature"`
}
type Profile struct {
	Type          string        `yaml:"type" json:"type"`
	Rate          float64       `yaml:"rate" json:"rate"`
	Start         float64       `yaml:"start" json:"start"`
	End           float64       `yaml:"end" json:"end"`
	Step          float64       `yaml:"step" json:"step"`
	Max           float64       `yaml:"max" json:"max"`
	Min           float64       `yaml:"min" json:"min"`
	Baseline      float64       `yaml:"baseline" json:"baseline"`
	Peak          float64       `yaml:"peak" json:"peak"`
	Amplitude     float64       `yaml:"amplitude" json:"amplitude"`
	Phase         float64       `yaml:"phase" json:"phase"`
	Interval      time.Duration `yaml:"interval" json:"interval"`
	SpikeDuration time.Duration `yaml:"spike_duration" json:"spike_duration"`
	Period        time.Duration `yaml:"period" json:"period"`
	Duration      time.Duration `yaml:"duration" json:"duration"`
	Warmup        time.Duration `yaml:"warmup" json:"warmup"`
	Steady        time.Duration `yaml:"steady" json:"steady"`
	Cooldown      time.Duration `yaml:"cooldown" json:"cooldown"`
	Distribution  string        `yaml:"distribution" json:"distribution"`
	Repeat        int           `yaml:"repeat" json:"repeat"`
	Stages        []Stage       `yaml:"stages" json:"stages"`
}
type Stage struct {
	Duration time.Duration `yaml:"duration" json:"duration"`
	Profile  string        `yaml:"profile" json:"profile"`
}
type Generator struct {
	Type          string             `yaml:"type" json:"type"`
	Presets       []string           `yaml:"presets" json:"presets"`
	Cardinality   Cardinality        `yaml:"cardinality" json:"cardinality"`
	MetricTypes   map[string]float64 `yaml:"metric_types" json:"metric_types"`
	Labels        map[string]Label   `yaml:"labels" json:"labels"`
	ExemplarRatio float64            `yaml:"exemplar_ratio" json:"exemplar_ratio"`
	Styles        []Style            `yaml:"styles" json:"styles"`
	Severity      map[string]float64 `yaml:"severity" json:"severity"`
	MessageSize   MessageSize        `yaml:"message_size" json:"message_size"`
	Stacktrace    Stacktrace         `yaml:"stacktrace" json:"stacktrace"`
	Attributes    Attributes         `yaml:"attributes" json:"attributes"`
	Multiline     Multiline          `yaml:"multiline" json:"multiline"`
	Topology      Topology           `yaml:"topology" json:"topology"`
	Providers     []Provider         `yaml:"providers" json:"providers"`
	ErrorRate     float64            `yaml:"error_rate" json:"error_rate"`
}
type Cardinality struct {
	ActiveSeries   int     `yaml:"active_series" json:"active_series"`
	ChurnPerSecond float64 `yaml:"churn_per_second" json:"churn_per_second"`
}
type Label struct {
	Cardinality int `yaml:"cardinality" json:"cardinality"`
}
type Style struct {
	Name   string  `yaml:"name" json:"name"`
	Weight float64 `yaml:"weight" json:"weight"`
}
type MessageSize struct {
	Distribution string `yaml:"distribution" json:"distribution"`
	MinBytes     int    `yaml:"min_bytes" json:"min_bytes"`
	MaxBytes     int    `yaml:"max_bytes" json:"max_bytes"`
	MeanBytes    int    `yaml:"mean_bytes" json:"mean_bytes"`
	MedianBytes  int    `yaml:"median_bytes" json:"median_bytes"`
}
type Stacktrace struct {
	Probability  float64 `yaml:"probability" json:"probability"`
	MinFrames    int     `yaml:"min_frames" json:"min_frames"`
	MaxFrames    int     `yaml:"max_frames" json:"max_frames"`
	NestedCauses int     `yaml:"nested_causes" json:"nested_causes"`
}
type Attributes struct {
	MinCount int `yaml:"min_count" json:"min_count"`
	MaxCount int `yaml:"max_count" json:"max_count"`
}
type Multiline struct {
	Enabled  bool `yaml:"enabled" json:"enabled"`
	MaxLines int  `yaml:"max_lines" json:"max_lines"`
}
type Topology struct {
	Type        string `yaml:"type" json:"type"`
	MinDepth    int    `yaml:"min_depth" json:"min_depth"`
	MaxDepth    int    `yaml:"max_depth" json:"max_depth"`
	MinSpans    int    `yaml:"min_spans" json:"min_spans"`
	MaxSpans    int    `yaml:"max_spans" json:"max_spans"`
	MaxChildren int    `yaml:"max_children" json:"max_children"`
}
type Provider struct {
	Type   string  `yaml:"type" json:"type"`
	Weight float64 `yaml:"weight" json:"weight"`
}
type Exporter struct {
	Type        string `yaml:"type" json:"type"`
	Version     string `yaml:"version" json:"version"`
	Endpoint    string `yaml:"endpoint" json:"endpoint"`
	Path        string `yaml:"path" json:"path"`
	Encoding    string `yaml:"encoding" json:"encoding"`
	Compression string `yaml:"compression" json:"compression"`
	TLS         *TLS   `yaml:"tls" json:"tls"`
	Auth        *Auth  `yaml:"auth" json:"auth"`
}
type TLS struct {
	Enabled            bool   `yaml:"enabled" json:"enabled"`
	InsecureSkipVerify bool   `yaml:"insecure_skip_verify" json:"insecure_skip_verify"`
	CAFile             string `yaml:"ca_file" json:"ca_file"`
}
type Auth struct {
	TokenEnv string `yaml:"token_env" json:"token_env"`
	token    string `yaml:"-" json:"-"`
}
type Pipeline struct {
	Name      string   `yaml:"name" json:"name"`
	Signal    string   `yaml:"signal" json:"signal"`
	Generator string   `yaml:"generator" json:"generator"`
	Profile   string   `yaml:"profile" json:"profile"`
	RateUnit  string   `yaml:"rate_unit" json:"rate_unit"`
	Workers   *int     `yaml:"workers" json:"workers"`
	Batch     Batch    `yaml:"batch" json:"batch"`
	Queue     Queue    `yaml:"queue" json:"queue"`
	Fanout    Fanout   `yaml:"fanout" json:"fanout"`
	Exporters []string `yaml:"exporters" json:"exporters"`
}
type Batch struct {
	MaxItems      int           `yaml:"max_items" json:"max_items"`
	MaxBytes      string        `yaml:"max_bytes" json:"max_bytes"`
	FlushInterval time.Duration `yaml:"flush_interval" json:"flush_interval"`
}
type Queue struct {
	Capacity int    `yaml:"capacity" json:"capacity"`
	MaxBytes string `yaml:"max_bytes" json:"max_bytes"`
	Policy   string `yaml:"policy" json:"policy"`
}
type Fanout struct {
	Mode               string `yaml:"mode" json:"mode"`
	SlowExporterPolicy string `yaml:"slow_exporter_policy" json:"slow_exporter_policy"`
}
type Transport struct {
	Timeout     time.Duration `yaml:"timeout" json:"timeout"`
	MaxInFlight int           `yaml:"max_in_flight" json:"max_in_flight"`
	Keepalive   time.Duration `yaml:"keepalive" json:"keepalive"`
	Retry       Retry         `yaml:"retry" json:"retry"`
}
type Retry struct {
	Enabled        bool          `yaml:"enabled" json:"enabled"`
	MaxAttempts    int           `yaml:"max_attempts" json:"max_attempts"`
	InitialBackoff time.Duration `yaml:"initial_backoff" json:"initial_backoff"`
	MaxBackoff     time.Duration `yaml:"max_backoff" json:"max_backoff"`
	Jitter         float64       `yaml:"jitter" json:"jitter"`
}
type Observability struct {
	Metrics Server  `yaml:"metrics" json:"metrics"`
	Health  Server  `yaml:"health" json:"health"`
	Pprof   Server  `yaml:"pprof" json:"pprof"`
	Logging Logging `yaml:"logging" json:"logging"`
}
type Server struct {
	Enabled bool   `yaml:"enabled" json:"enabled"`
	Listen  string `yaml:"listen" json:"listen"`
	Path    string `yaml:"path" json:"path"`
}
type Logging struct {
	Level  string `yaml:"level" json:"level"`
	Format string `yaml:"format" json:"format"`
}
type Report struct {
	Enabled  bool          `yaml:"enabled" json:"enabled"`
	Interval time.Duration `yaml:"interval" json:"interval"`
	Format   string        `yaml:"format" json:"format"`
	Output   string        `yaml:"output" json:"output"`
}
