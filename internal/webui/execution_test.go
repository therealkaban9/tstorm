package webui

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestZonalLaunchAndCleanup(t *testing.T) {
	source, err := os.ReadFile("../../configs/examples/traces.yaml")
	if err != nil {
		t.Fatal(err)
	}
	source = []byte(strings.Replace(string(source), "  duration: 30s", "  duration: 30s\n  trace_replicas: 2\n  trace_checks: {min_generated_traces_per_second: 40}", 1))
	zones, err := parseZones("PA2, GZ1")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := parseZones("PA2,pa2"); err == nil {
		t.Fatal("duplicate zone accepted")
	}
	_, packed, err := prepareScenario(source, nil, false, len(zones))
	if err != nil {
		t.Fatal(err)
	}
	local, _, err := prepareScenario(source, nil, true, 0)
	minimum := local.Runtime.TraceChecks.MinGeneratedRate
	if err != nil || local.Runtime.TraceReplicas != 1 || local.Profiles["local"].Rate != 50 || minimum == nil || *minimum != 40 {
		t.Fatalf("unexpected in-process rate or replica count: %+v, %v", local.Runtime, err)
	}
	tokenFile := filepath.Join(t.TempDir(), "token")
	if err := os.WriteFile(tokenFile, []byte("token"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, fail := range []bool{false, true} {
		k := &kube{base: "https://kube.example", namespace: "load", tokenFile: tokenFile, zones: zones, nodeWorkload: "load-testing"}
		var names, removed []string
		k.client = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			switch r.Method {
			case http.MethodDelete:
				removed = append(removed, r.URL.Path)
				return response(`{}`), nil
			case http.MethodPost:
				var payload struct {
					Metadata metadata
					Spec     struct {
						Parallelism int
						Template    struct {
							Metadata metadata
							Spec     struct {
								NodeSelector map[string]string
								Tolerations  []map[string]string
								Containers   []struct {
									Env []struct{ Name, Value string }
								}
							}
						}
					}
				}
				if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
					t.Fatal(err)
				}
				name := payload.Metadata.Name
				index := len(names)
				names = append(names, name)
				group := payload.Metadata.Labels[runLabel]
				spec := payload.Spec.Template.Spec
				suffix := []string{"-pa2-1", "-gz1-2"}[index]
				if !validZonalRun(group) || name != group+suffix || payload.Spec.Parallelism != 1 ||
					spec.NodeSelector["topology.kubernetes.io/zone"] != zones[index] || payload.Spec.Template.Metadata.Labels[runLabel] != group ||
					spec.NodeSelector["workload"] != "load-testing" || len(spec.Tolerations) != 1 ||
					spec.Tolerations[0]["value"] != "load-testing" || spec.Tolerations[0]["effect"] != "NoSchedule" {
					t.Fatalf("unexpected placement: %+v", payload)
				}
				env := spec.Containers[0].Env
				raw, err := base64.StdEncoding.DecodeString(env[0].Value)
				if err != nil || !strings.Contains(string(raw), "trace_replicas: 2") ||
					!strings.Contains(string(raw), "min_generated_traces_per_second: 20") || env[1].Value != group {
					t.Fatalf("unexpected runner configuration: %s (%v)", raw, err)
				}
				resp := response(`{"metadata":{"name":"` + name + `"}}`)
				if fail && index == 1 {
					resp.StatusCode = http.StatusForbidden
				}
				return resp, nil
			default:
				t.Fatalf("unexpected request %s %s", r.Method, r.URL)
				return nil, nil
			}
		})}
		run, err := k.launchZonal(t.Context(), "traces-local", packed, 90)
		if !fail && (err != nil || len(run.Jobs) != 2 || len(removed) != 0) {
			t.Fatalf("run=%+v cleanup=%v error=%v", run, removed, err)
		}
		if fail && (err == nil || len(removed) != 2 || !strings.HasSuffix(removed[0], names[0]) || !strings.HasSuffix(removed[1], names[1])) {
			t.Fatalf("incomplete cleanup: jobs=%v cleanup=%v err=%v", names, removed, err)
		}
	}
}

func TestInProcessRun(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	a := &app{local: new(localRunner)}
	handler := a.handler(ctx)
	request := func(method, path, body string, status int) string {
		t.Helper()
		w := httptest.NewRecorder()
		req := httptest.NewRequest(method, "http://127.0.0.1"+path, strings.NewReader(body))
		handler.ServeHTTP(w, req)
		if w.Code != status {
			t.Fatalf("%s %s: HTTP %d, want %d: %s", method, path, w.Code, status, w.Body)
		}
		return w.Body.String()
	}
	source := request(http.MethodGet, "/api/scenarios/example", "", 200)
	req := httptest.NewRequest(http.MethodPost, "http://127.0.0.1/api/runs", strings.NewReader(source))
	req.Header.Set("Origin", "https://elsewhere.example")
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, req)
	if w.Code != 403 {
		t.Fatalf("cross-origin start returned HTTP %d", w.Code)
	}
	data := request(http.MethodPost, "/api/runs?mode=local", source, 201)
	var started run
	if err := json.Unmarshal([]byte(data), &started); err != nil {
		t.Fatal(err)
	}
	request(http.MethodPost, "/api/runs?mode=local", source, 409)
	cancel()
	wait, release := context.WithTimeout(t.Context(), 5*time.Second)
	defer release()
	if err := a.local.wait(wait); err != nil {
		t.Fatal(err)
	}
	list := request(http.MethodGet, "/api/runs", "", 200)
	if !strings.Contains(list, `"status":"Canceled"`) {
		t.Fatalf("missing terminal status: %s", list)
	}
	path := "/api/runs/" + started.Name
	request(http.MethodGet, path+"/pods", "", 200)
	request(http.MethodGet, path+"/logs/other", "", 404)
	logs := request(http.MethodGet, path+"/logs/"+localPod, "", 200)
	if !strings.Contains(logs, "in-process workload finished") {
		t.Fatalf("missing terminal log: %s", logs)
	}
	metrics := request(http.MethodGet, path+"/metrics", "", 200)
	if !strings.Contains(metrics, `"generated"`) || !strings.Contains(metrics, `"memory"`) {
		t.Fatalf("missing chart samples: %s", metrics)
	}
}
