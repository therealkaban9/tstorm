package webui

import (
	"context"
	"crypto/subtle"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"tstorm/internal/config"
)

//go:embed static
var assets embed.FS

type Options struct {
	Listen, Scenarios, Token, Image, Prometheus, PrometheusToken string
	Kubernetes                                                   bool
	NodeWorkload                                                 string
	AllowedEndpoints                                             []string
}

type app struct {
	options Options
	kube    *kube
	prom    *http.Client
	allowed map[string]bool
}

func Serve(ctx context.Context, options Options) error {
	host, _, err := net.SplitHostPort(options.Listen)
	if err != nil {
		return fmt.Errorf("invalid UI listen address: %w", err)
	}
	if options.Token == "" && (options.Kubernetes || (host != "localhost" && !net.ParseIP(host).IsLoopback())) {
		return fmt.Errorf("a UI token is required outside loopback preview mode")
	}
	if options.NodeWorkload != "" && (!options.Kubernetes || !resourceName.MatchString(options.NodeWorkload)) {
		return fmt.Errorf("node-workload requires Kubernetes mode and a DNS label")
	}
	if options.Prometheus != "" {
		parsed, err := url.Parse(options.Prometheus)
		if err != nil || parsed.Host == "" || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" {
			return fmt.Errorf("invalid Prometheus base URL")
		}
	}
	a := &app{options: options, prom: &http.Client{Timeout: 5 * time.Second, CheckRedirect: noRedirect}, allowed: map[string]bool{}}
	for _, endpoint := range options.AllowedEndpoints {
		a.allowed[strings.TrimSpace(endpoint)] = true
	}
	if options.Kubernetes {
		a.kube, err = inCluster(options.Image)
		if err != nil {
			return err
		}
		a.kube.nodeWorkload = options.NodeWorkload
	}
	listener, err := (&net.ListenConfig{}).Listen(ctx, "tcp", options.Listen)
	if err != nil {
		return err
	}
	server := &http.Server{Handler: a.handler(), ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 10 * time.Second, WriteTimeout: 35 * time.Second, IdleTimeout: 30 * time.Second}
	done := make(chan error, 1)
	go func() { done <- server.Serve(listener) }()
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
		shutdown, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		if err := server.Shutdown(shutdown); err != nil {
			return errors.Join(err, server.Close())
		}
		return ctx.Err()
	}
}

func (a *app) handler() http.Handler {
	mux := http.NewServeMux()
	static, _ := fs.Sub(assets, "static")
	mux.Handle("GET /", http.FileServer(http.FS(static)))
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) })
	mux.Handle("GET /favicon.ico", http.RedirectHandler("/favicon.png", http.StatusTemporaryRedirect))
	mux.HandleFunc("GET /api/info", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, map[string]bool{"kubernetes": a.kube != nil})
	})
	mux.HandleFunc("GET /api/scenarios", a.scenarios)
	mux.HandleFunc("GET /api/scenarios/{name}", a.scenario)
	mux.HandleFunc("POST /api/validate", a.submit)
	mux.HandleFunc("POST /api/runs", a.submit)
	mux.HandleFunc("GET /api/runs", a.runs)
	mux.HandleFunc("GET /api/runs/{name}/pods", a.pods)
	mux.HandleFunc("GET /api/runs/{name}/logs/{pod}", a.logs)
	mux.HandleFunc("GET /api/runs/{name}/metrics", a.metrics)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Security-Policy", "default-src 'self'; object-src 'none'; base-uri 'none'; frame-ancestors 'none'")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Cache-Control", "no-store")
		if strings.HasPrefix(r.URL.Path, "/api/") && a.options.Token != "" &&
			subtle.ConstantTimeCompare([]byte(r.Header.Get("Authorization")), []byte("Bearer "+a.options.Token)) != 1 {
			writeError(w, 401, "UI token required")
			return
		}
		mux.ServeHTTP(w, r)
	})
}

func writeJSON(w http.ResponseWriter, code int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(value) // A disconnected client cannot receive a response.
}

func writeError(w http.ResponseWriter, code int, message string) {
	writeJSON(w, code, map[string]string{"error": message})
}

func (a *app) scenarios(w http.ResponseWriter, _ *http.Request) {
	names := []string{}
	if a.kube == nil {
		names = append(names, "example")
	}
	if a.options.Scenarios != "" {
		entries, err := os.ReadDir(a.options.Scenarios)
		if err != nil {
			writeError(w, 500, "Could not read mounted scenarios")
			return
		}
		for _, e := range entries {
			name := strings.TrimSuffix(e.Name(), ".yaml")
			if strings.HasSuffix(e.Name(), ".yaml") && name != "example" && resourceName.MatchString(name) && !e.IsDir() {
				names = append(names, name)
			}
		}
	}
	writeJSON(w, 200, names)
}

func (a *app) scenario(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	var data []byte
	var err error
	if name == "example" {
		if a.kube != nil {
			writeError(w, 404, "Scenario not found")
			return
		}
		data, err = config.Render(config.Example())
	} else {
		if a.options.Scenarios == "" || !resourceName.MatchString(name) {
			writeError(w, 404, "Scenario not found")
			return
		}
		file, openErr := os.Open(filepath.Join(a.options.Scenarios, name+".yaml"))
		if openErr != nil {
			writeError(w, 404, "Scenario not found")
			return
		}
		data, err = boundedRead(file, maxScenario)
		err = errors.Join(err, file.Close())
	}
	if err != nil {
		writeError(w, 500, "Could not read scenario")
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	_, _ = w.Write(data)
}

func (a *app) submit(w http.ResponseWriter, r *http.Request) {
	data, err := boundedRead(r.Body, maxScenario)
	if err != nil {
		writeError(w, 413, "Scenario exceeds 48 KiB")
		return
	}
	cfg, packed, err := prepareScenario(data, a.allowed)
	if err != nil {
		writeError(w, 400, err.Error())
		return
	}
	name := cfg.Metadata.Name
	if !resourceName.MatchString(name) {
		writeError(w, 400, "Scenario name must be a DNS label")
		return
	}
	if r.URL.Path == "/api/validate" {
		writeJSON(w, 200, map[string]string{"name": name})
		return
	}
	if a.kube == nil {
		writeError(w, 503, "Launch requires Kubernetes mode")
		return
	}
	result, err := a.kube.launch(r.Context(), name, packed, max(1, cfg.Runtime.TraceReplicas), int(cfg.Runtime.Duration.Seconds())+60)
	if err != nil {
		writeError(w, 502, "Could not create run: "+err.Error())
		return
	}
	writeJSON(w, 201, result)
}

func (a *app) runs(w http.ResponseWriter, r *http.Request) {
	if a.kube == nil {
		writeJSON(w, 200, []run{})
		return
	}
	runs, err := a.kube.list(r.Context())
	if err != nil {
		writeError(w, 502, "Could not list Kubernetes runs")
		return
	}
	writeJSON(w, 200, runs)
}

func (a *app) ownedPods(w http.ResponseWriter, r *http.Request) ([]string, bool) {
	if a.kube == nil || !resourceName.MatchString(r.PathValue("name")) {
		writeError(w, 404, "Run not found")
		return nil, false
	}
	pods, err := a.kube.ownedPods(r.Context(), r.PathValue("name"))
	if err != nil {
		writeError(w, 404, "Run is unavailable")
		return nil, false
	}
	return pods, true
}

func (a *app) pods(w http.ResponseWriter, r *http.Request) {
	if pods, ok := a.ownedPods(w, r); ok {
		writeJSON(w, 200, pods)
	}
}

func (a *app) logs(w http.ResponseWriter, r *http.Request) {
	pods, ok := a.ownedPods(w, r)
	if !ok {
		return
	}
	for _, pod := range pods {
		if pod == r.PathValue("pod") {
			data, err := a.kube.logs(r.Context(), pod)
			if err != nil {
				writeError(w, 502, "Logs are not available yet")
				return
			}
			w.Header().Set("Content-Type", "text/plain; charset=utf-8")
			_, _ = w.Write(data)
			return
		}
	}
	writeError(w, 404, "Pod not found")
}
