package localrun

import (
	"bytes"
	"os"
	"testing"
	"time"

	"tstorm/internal/config"
)

func TestTraceNamespaceSeparatesReplicas(t *testing.T) {
	data, err := os.ReadFile("../../configs/examples/traces.yaml")
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(bytes.NewReader(data), func(string) (string, bool) { return "", false }, config.Overrides{})
	if err != nil {
		t.Fatal(err)
	}
	id := func(namespace string) [16]byte {
		t.Helper()
		cfg.Runtime.TraceNamespace = namespace
		plan, err := makeTracePlan(cfg)
		if err != nil {
			t.Fatal(err)
		}
		return plan.generator.Generate(nil, 7, time.Unix(1, 0)).ID
	}
	first := id("pod-a")
	if first == id("pod-b") || first != id("pod-a") {
		t.Fatal("replicas must have distinct, deterministic trace namespaces")
	}
}
