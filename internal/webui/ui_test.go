package webui

import (
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"tstorm/internal/config"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func response(body string) *http.Response {
	return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body)), Header: make(http.Header)}
}

func TestWorkbenchLaunchLogsAndMetrics(t *testing.T) {
	dir := t.TempDir()
	tokenFile := filepath.Join(dir, "token")
	if err := os.WriteFile(tokenFile, []byte("service-token"), 0600); err != nil {
		t.Fatal(err)
	}
	k := &kube{base: "https://kube.example", namespace: "loadtest", tokenFile: tokenFile, image: "example/tstorm:v1", nodeWorkload: "tracing-performance-demo"}
	var launched bool
	k.client = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if r.Header.Get("Authorization") != "Bearer service-token" {
			t.Fatal("missing service account auth")
		}
		switch {
		case r.Method == "POST" && r.URL.Path == k.jobsPath():
			var payload struct {
				Spec struct {
					Template struct {
						Spec struct {
							NodeSelector map[string]string
							Tolerations  []map[string]string
							Automount    bool `json:"automountServiceAccountToken"`
							Containers   []struct {
								Image string
								Env   []struct{ Name, Value string }
							}
						}
					}
				}
			}
			if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
				t.Fatal(err)
			}
			pod := payload.Spec.Template.Spec
			if pod.Automount || len(pod.Containers) != 1 || pod.Containers[0].Image != k.image {
				t.Fatalf("unexpected pod spec: %+v", pod)
			}
			if pod.NodeSelector["workload"] != k.nodeWorkload || len(pod.Tolerations) != 1 ||
				pod.Tolerations[0]["value"] != k.nodeWorkload || pod.Tolerations[0]["effect"] != "NoSchedule" {
				t.Fatalf("unexpected runner workload placement: %+v", pod)
			}
			env := pod.Containers[0].Env[0]
			cfg, err := base64.StdEncoding.DecodeString(env.Value)
			if err != nil || env.Name != "TSTORM_CONFIG_BASE64" || !strings.Contains(string(cfg), "0.0.0.0:9090") {
				t.Fatalf("bad worker configuration: %v", err)
			}
			launched = true
			return response(`{"metadata":{"name":"tstorm-ui-test","uid":"job-uid","labels":{"tstorm.io/ui":"true"}}}`), nil
		case r.URL.Path == k.jobsPath()+"/tstorm-ui-test":
			return response(`{"metadata":{"uid":"job-uid","labels":{"tstorm.io/ui":"true"}}}`), nil
		case r.URL.Path == k.podsPath():
			return response(`{"items":[{"metadata":{"name":"pod-owned","ownerReferences":[{"kind":"Job","uid":"job-uid"}]}},{"metadata":{"name":"pod-other","ownerReferences":[{"kind":"Job","uid":"other"}]}}]}`), nil
		case r.URL.Path == k.podsPath()+"/pod-owned/log":
			return response("generator log"), nil
		default:
			t.Fatalf("unexpected request: %s %s", r.Method, r.URL)
			return nil, nil
		}
	})}
	scenario, err := config.Render(config.Example())
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"scenario.yaml", "scenario-25k.yaml"} {
		if err := os.WriteFile(filepath.Join(dir, name), scenario, 0600); err != nil {
			t.Fatal(err)
		}
	}
	promCalls := 0
	a := app{options: Options{Token: "ui-token", Scenarios: dir, Prometheus: "http://prom.example"}, kube: k,
		prom: &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			promCalls++
			q := r.URL.Query().Get("query")
			if !strings.Contains(q, `namespace="loadtest",pod=~"pod-owned"`) || strings.Contains(q, "pod-other") {
				t.Fatalf("unscoped query %q", q)
			}
			return response(`{"status":"success","data":{"result":[{"metric":{},"values":[[1,"2"]]}]}}`), nil
		})}}
	handler := a.handler(t.Context())
	request := func(method, path, body, token string, want int) string {
		t.Helper()
		w := httptest.NewRecorder()
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		handler.ServeHTTP(w, req)
		if w.Code != want {
			t.Fatalf("%s %s: got %d want %d: %s", method, path, w.Code, want, w.Body.String())
		}
		return w.Body.String()
	}
	request("POST", "/api/runs", "", "", 401)
	catalog := request("GET", "/api/scenarios", "", "ui-token", 200)
	if strings.TrimSpace(catalog) != `["scenario-25k","scenario"]` {
		t.Fatalf("unexpected Kubernetes scenario catalog: %s", catalog)
	}
	request("GET", "/api/scenarios/example", "", "ui-token", 404)
	request("GET", "/api/scenarios/scenario-25k", "", "ui-token", 200)
	mounted := request("GET", "/api/scenarios/scenario", "", "ui-token", 200)
	request("POST", "/api/validate", "x: y", "ui-token", 400)
	request("POST", "/api/validate", mounted, "ui-token", 200)
	request("POST", "/api/runs", mounted, "ui-token", 201)
	if !launched {
		t.Fatal("no Job was created")
	}
	request("GET", "/api/runs/tstorm-ui-test/logs/pod-other", "", "ui-token", 404)
	if got := request("GET", "/api/runs/tstorm-ui-test/logs/pod-owned", "", "ui-token", 200); got != "generator log" {
		t.Fatalf("logs: %q", got)
	}
	request("GET", "/api/runs/tstorm-ui-test/metrics", "", "ui-token", 200)
	if promCalls != 5 {
		t.Fatalf("Prometheus queries: %d", promCalls)
	}
}

func TestWorkbenchRejectsUnapprovedExporters(t *testing.T) {
	source, err := os.ReadFile("../../configs/examples/traces-tempo.yaml")
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := prepareScenario(source, nil, false, 0); err == nil {
		t.Fatal("unapproved endpoint accepted")
	}
	if _, _, err := prepareScenario(source, map[string]bool{"http://127.0.0.1:14318/v1/traces": true}, false, 0); err != nil {
		t.Fatal(err)
	}
}
