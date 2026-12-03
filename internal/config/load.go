package config

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"go.yaml.in/yaml/v3"
)

const (
	maxConfigBytes   = 1 << 20
	maxConfigDepth   = 64
	maxConfigNodes   = 100_000
	maxExpandedBytes = 4 << 20
)

var envName = regexp.MustCompile("^[A-Za-z_][A-Za-z0-9_]*$")

// LookupEnv returns the value and presence of an environment variable.
type LookupEnv func(string) (string, bool)

// Overrides contains only CLI flags explicitly supplied by the caller.
type Overrides struct {
	Duration        *time.Duration
	ShutdownTimeout *time.Duration
	Seed            *int64
	Workers         *int
	LogLevel        *string
	LogFormat       *string
}

// Load reads one scenario and overlays explicit CLI values on environment and YAML settings.
func Load(r io.Reader, lookup LookupEnv, overrides Overrides) (Scenario, error) {
	if lookup == nil {
		lookup = os.LookupEnv
	}
	input, err := io.ReadAll(io.LimitReader(r, maxConfigBytes+1))
	if err != nil {
		return Scenario{}, fmt.Errorf("read config: %w", err)
	}
	if len(input) > maxConfigBytes {
		return Scenario{}, fmt.Errorf("config exceeds %d bytes", maxConfigBytes)
	}
	decoder := yaml.NewDecoder(bytes.NewReader(input))
	var doc yaml.Node
	if err := decoder.Decode(&doc); err != nil || len(doc.Content) != 1 {
		return Scenario{}, errors.New("config must contain one valid YAML document")
	}
	var extra yaml.Node
	if err := decoder.Decode(&extra); !errors.Is(err, io.EOF) {
		return Scenario{}, errors.New("config must contain exactly one YAML document")
	}

	resolver := nodeResolver{lookup: lookup, nodesLeft: maxConfigNodes, bytesLeft: maxExpandedBytes}
	node, err := resolver.resolve(doc.Content[0], reflect.TypeFor[Scenario](), "$", 0)
	if err != nil {
		return Scenario{}, err
	}
	cfg := defaults()
	if err := node.Decode(&cfg); err != nil {
		return Scenario{}, errors.New("config contains a value outside its supported type or range")
	}
	if err := applyOverrides(&cfg, lookup, overrides); err != nil {
		return Scenario{}, err
	}
	for _, name := range slices.Sorted(maps.Keys(cfg.Exporters)) {
		exporter := cfg.Exporters[name]
		if exporter.Auth == nil || exporter.Auth.TokenEnv == "" {
			continue
		}
		if !envName.MatchString(exporter.Auth.TokenEnv) {
			return Scenario{}, fmt.Errorf("exporters.%s.auth.token_env: invalid environment variable name", name)
		}
		token, ok := lookup(exporter.Auth.TokenEnv)
		if !ok || token == "" {
			return Scenario{}, fmt.Errorf("exporters.%s.auth.token_env: required secret is missing", name)
		}
		exporter.Auth.token = token
	}
	return cfg, nil
}

func defaults() Scenario {
	return Scenario{
		Runtime: Runtime{Duration: time.Minute, Workers: 1, Seed: 1, ShutdownTimeout: 10 * time.Second,
			Limits: Limits{MemorySoftLimit: "512MiB", MaxQueueBytes: "64MiB", MaxActiveSeries: 100_000, MaxPayloadBytes: "4MiB"}},
		Scheduler:     Scheduler{Mode: "open_loop", Resolution: 10 * time.Millisecond, MaxCatchupBurst: 1000, OverloadPolicy: "drop_newest"},
		Faker:         Faker{Mode: "hybrid", Locale: "en_US"},
		Compatibility: Compatibility{UnsupportedFeature: "error"},
		Transport: Transport{Timeout: 10 * time.Second, Keepalive: 30 * time.Second, MaxInFlight: 16,
			Retry: Retry{MaxAttempts: 3, InitialBackoff: 100 * time.Millisecond, MaxBackoff: 5 * time.Second, Jitter: .2}},
		Observability: Observability{
			Metrics: Server{Listen: "127.0.0.1:9090", Path: "/metrics"},
			Pprof:   Server{Listen: "127.0.0.1:6060"},
			Logging: Logging{Level: "info", Format: "text"},
		},
		Report: Report{Interval: 5 * time.Second, Format: "json"},
	}
}

// Token returns the resolved secret for configuring the exporter.
func (a Auth) Token() string { return a.token }

// String keeps credential bytes out of ordinary diagnostic formatting.
func (a Auth) String() string { return "Auth{token: [REDACTED]}" }

// GoString keeps credential bytes out of Go-syntax diagnostic formatting.
func (a Auth) GoString() string { return a.String() }

func applyOverrides(cfg *Scenario, lookup LookupEnv, o Overrides) error {
	return errors.Join(
		setOverride(&cfg.Runtime.Duration, o.Duration, lookup, "TSTORM_DURATION", time.ParseDuration),
		setOverride(&cfg.Runtime.ShutdownTimeout, o.ShutdownTimeout, lookup, "TSTORM_SHUTDOWN_TIMEOUT", time.ParseDuration),
		setOverride(&cfg.Runtime.Seed, o.Seed, lookup, "TSTORM_SEED", func(v string) (int64, error) { return strconv.ParseInt(v, 10, 64) }),
		setOverride(&cfg.Runtime.Workers, o.Workers, lookup, "TSTORM_WORKERS", strconv.Atoi),
		setOverride(&cfg.Observability.Logging.Level, o.LogLevel, lookup, "TSTORM_LOG_LEVEL", identity),
		setOverride(&cfg.Observability.Logging.Format, o.LogFormat, lookup, "TSTORM_LOG_FORMAT", identity),
	)
}

func identity(value string) (string, error) { return value, nil }

func setOverride[T any](dst *T, flag *T, lookup LookupEnv, name string, parse func(string) (T, error)) error {
	if flag != nil {
		*dst = *flag
		return nil
	}
	if raw, ok := lookup(name); ok {
		value, err := parse(raw)
		if err != nil {
			return fmt.Errorf("%s: invalid override value", name)
		}
		*dst = value
	}
	return nil
}

type nodeResolver struct {
	lookup    LookupEnv
	nodesLeft int
	bytesLeft int
}

func (r *nodeResolver) resolve(src *yaml.Node, want reflect.Type, path string, depth int) (*yaml.Node, error) {
	r.nodesLeft--
	if depth > maxConfigDepth || r.nodesLeft < 0 {
		return nil, fmt.Errorf("%s: YAML nesting or expansion limit exceeded", path)
	}
	if src.Kind == yaml.AliasNode {
		return r.resolve(src.Alias, want, path, depth+1)
	}
	if want.Kind() == reflect.Pointer {
		want = want.Elem()
	}

	node := *src
	node.Content = nil
	node.Anchor = ""
	switch src.Kind {
	case yaml.MappingNode:
		return r.mapping(&node, src, want, path, depth)
	case yaml.SequenceNode:
		if want.Kind() != reflect.Slice {
			return nil, fmt.Errorf("%s: unexpected list", path)
		}
		for i, child := range src.Content {
			value, err := r.resolve(child, want.Elem(), fmt.Sprintf("%s[%d]", path, i), depth+1)
			if err != nil {
				return nil, err
			}
			node.Content = append(node.Content, value)
		}
	case yaml.ScalarNode:
		if err := r.scalar(&node, want, path); err != nil {
			return nil, err
		}
	default:
		return nil, fmt.Errorf("%s: unsupported YAML value", path)
	}
	return &node, nil
}

func (r *nodeResolver) mapping(node, src *yaml.Node, want reflect.Type, path string, depth int) (*yaml.Node, error) {
	if want.Kind() != reflect.Struct && want.Kind() != reflect.Map {
		return nil, fmt.Errorf("%s: unexpected mapping", path)
	}
	keys := make(map[string]bool, len(src.Content)/2)
	for i := 0; i < len(src.Content); i += 2 {
		key := src.Content[i]
		if key.Kind != yaml.ScalarNode || key.Tag != "!!str" || key.Value == "<<" {
			return nil, fmt.Errorf("%s: expected string key; YAML merges are unsupported", path)
		}
		if len(key.Value) > 256 {
			return nil, fmt.Errorf("%s: mapping key exceeds 256 bytes", path)
		}
		r.bytesLeft -= len(key.Value)
		if r.bytesLeft < 0 {
			return nil, fmt.Errorf("%s: expanded YAML exceeds byte budget", path)
		}
		childPath := path + "." + key.Value
		if keys[key.Value] {
			return nil, fmt.Errorf("%s: duplicate field", childPath)
		}
		keys[key.Value] = true
		var fieldType reflect.Type
		if want.Kind() == reflect.Map {
			fieldType = want.Elem()
		} else {
			for j := 0; j < want.NumField(); j++ {
				field := want.Field(j)
				if field.PkgPath == "" && field.Tag.Get("yaml") == key.Value {
					fieldType = field.Type
					break
				}
			}
		}
		if fieldType == nil {
			return nil, fmt.Errorf("%s: unknown field", childPath)
		}
		child, err := r.resolve(src.Content[i+1], fieldType, childPath, depth+1)
		if err != nil {
			return nil, err
		}
		node.Content = append(node.Content, key, child)
	}
	return node, nil
}

func (r *nodeResolver) scalar(node *yaml.Node, want reflect.Type, path string) error {
	if node.Tag == "!!null" {
		return fmt.Errorf("%s: null is not permitted", path)
	}
	if node.Tag == "!!str" && strings.Contains(node.Value, "${") {
		value, err := expand(node.Value, r.lookup, r.bytesLeft)
		if err != nil {
			return fmt.Errorf("%s: %w", path, err)
		}
		node.Value = value
		if want != reflect.TypeFor[time.Duration]() {
			switch want.Kind() {
			case reflect.Bool:
				node.Tag = "!!bool"
			case reflect.Int, reflect.Int64:
				node.Tag = "!!int"
			case reflect.Float64:
				node.Tag = "!!float"
			}
		}
	}
	r.bytesLeft -= len(node.Value)
	if r.bytesLeft < 0 {
		return fmt.Errorf("%s: expanded YAML exceeds byte budget", path)
	}
	tag := node.Tag
	valid := false
	switch {
	case want == reflect.TypeFor[time.Duration]():
		_, err := time.ParseDuration(node.Value)
		valid = tag == "!!str" && err == nil
	case want.Kind() == reflect.String:
		valid = tag == "!!str"
	case want.Kind() == reflect.Bool:
		_, err := strconv.ParseBool(node.Value)
		valid = tag == "!!bool" && err == nil
	case want.Kind() == reflect.Int || want.Kind() == reflect.Int64:
		var value int64
		valid = tag == "!!int" && node.Decode(&value) == nil && !reflect.Zero(want).OverflowInt(value)
	case want.Kind() == reflect.Float64:
		var value float64
		valid = (tag == "!!float" || tag == "!!int") && node.Decode(&value) == nil
	}
	if !valid {
		return fmt.Errorf("%s: expected %s", path, want)
	}
	return nil
}

func expand(input string, lookup LookupEnv, limit int) (string, error) {
	var out strings.Builder
	for {
		prefix, rest, found := strings.Cut(input, "${")
		if len(prefix) > limit-out.Len() {
			return "", errors.New("expanded YAML exceeds byte budget")
		}
		out.WriteString(prefix)
		if !found {
			return out.String(), nil
		}
		name, tail, closed := strings.Cut(rest, "}")
		if !closed || !envName.MatchString(name) {
			return "", errors.New("invalid environment reference")
		}
		value, ok := lookup(name)
		if !ok {
			return "", fmt.Errorf("environment variable %s is not set", name)
		}
		if len(value) > limit-out.Len() {
			return "", errors.New("expanded YAML exceeds byte budget")
		}
		out.WriteString(value)
		input = tail
	}
}
