package webui

import (
	"context"
	"crypto/subtle"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"tstorm/internal/config"
)

//go:embed static
var assets embed.FS

type Options struct {
	Listen, Scenarios, Token, Image, Prometheus, PrometheusToken string
	Kubernetes, Local                                            bool
	Zones, NodeWorkload                                          string
	AllowedEndpoints                                             []string
	Logs                                                         io.Writer
}

type app struct {
	options Options
	kube    *kube
	local   *localRunner
	prom    *http.Client
	allowed map[string]bool
}

func Serve(ctx context.Context, options Options) error {
	host, _, err := net.SplitHostPort(options.Listen)
	if err != nil {
		return fmt.Errorf("invalid UI listen address: %w", err)
	}
	if options.Token == "" && (options.Kubernetes || !isLoopback(host)) {
		return fmt.Errorf("a UI token is required for Kubernetes mode or a non-loopback listen address")
	}
	zones, err := parseZones(options.Zones)
	if err != nil {
		return err
	}
	if len(zones) > 0 && !options.Kubernetes {
		return fmt.Errorf("zones require Kubernetes mode")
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
		a.kube.zones = zones
		a.kube.nodeWorkload = options.NodeWorkload
	}
	if options.Local {
		a.local = &localRunner{logs: options.Logs}
	}
	listener, err := (&net.ListenConfig{}).Listen(ctx, "tcp", options.Listen)
	if err != nil {
		return err
	}
	runCtx, stopRuns := context.WithCancel(ctx)
	defer stopRuns()
	server := &http.Server{Handler: a.handler(runCtx), ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 10 * time.Second, WriteTimeout: 35 * time.Second, IdleTimeout: 30 * time.Second}
	done := make(chan error, 1)
	go func() { done <- server.Serve(listener) }()
	select {
	case err = <-done:
	case <-ctx.Done():
		stopRuns()
		shutdown, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		err = server.Shutdown(shutdown)
		if err != nil {
			err = errors.Join(err, server.Close())
		}
		err = errors.Join(ctx.Err(), err)
	}
	stopRuns()
	if a.local != nil {
		drain, cancel := context.WithTimeout(context.WithoutCancel(ctx), 22*time.Second)
		defer cancel()
		err = errors.Join(err, a.local.wait(drain))
	}
	return err
}

func isLoopback(host string) bool { return host == "localhost" || net.ParseIP(host).IsLoopback() }

func (a *app) handler(runCtx context.Context) http.Handler {
	mux := http.NewServeMux()
	static, _ := fs.Sub(assets, "static")
	mux.Handle("GET /", http.FileServer(http.FS(static)))
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) })
	mux.Handle("GET /favicon.ico", http.RedirectHandler("/favicon.png", http.StatusTemporaryRedirect))
	mux.HandleFunc("GET /api/info", func(w http.ResponseWriter, _ *http.Request) {
		info := struct {
			Kubernetes bool     `json:"kubernetes"`
			Local      bool     `json:"local"`
			Zones      []string `json:"zones,omitempty"`
		}{Kubernetes: a.kube != nil, Local: a.local != nil}
		if a.kube != nil {
			info.Zones = a.kube.zones
		}
		writeJSON(w, http.StatusOK, info)
	})
	mux.HandleFunc("GET /api/scenarios", a.scenarios)
	mux.HandleFunc("GET /api/scenarios/{name}", a.scenario)
	submit := func(w http.ResponseWriter, r *http.Request) { a.submit(runCtx, w, r) }
	mux.HandleFunc("POST /api/validate", submit)
	mux.HandleFunc("POST /api/runs", submit)
	mux.HandleFunc("GET /api/runs", a.runs)
	mux.HandleFunc("GET /api/runs/{name}/pods", a.pods)
	mux.HandleFunc("GET /api/runs/{name}/logs/{pod}", a.logs)
	mux.HandleFunc("GET /api/runs/{name}/metrics", a.metrics)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Security-Policy", "default-src 'self'; object-src 'none'; base-uri 'none'; frame-ancestors 'none'")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Cache-Control", "no-store")
		if a.local != nil && a.options.Token == "" {
			host, _, err := net.SplitHostPort(r.Host)
			if err != nil {
				host = strings.Trim(r.Host, "[]")
			}
			origin := r.Header.Get("Origin")
			if !isLoopback(host) || r.Header.Get("Sec-Fetch-Site") == "cross-site" || (origin != "" && origin != "http://"+r.Host) {
				writeError(w, 403, "Loopback workbench requires a local request")
				return
			}
		}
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

func (a *app) submit(runCtx context.Context, w http.ResponseWriter, r *http.Request) {
	mode := r.URL.Query().Get("mode")
	if mode == "" {
		switch {
		case a.kube != nil:
			mode = "kubernetes"
		case a.local != nil:
			mode = "local"
		default:
			mode = "preview"
		}
	}
	zones := 0
	switch mode {
	case "local":
		if a.local == nil {
			writeError(w, 400, "In-process mode is disabled")
			return
		}
	case "kubernetes":
		if a.kube == nil {
			writeError(w, 400, "Kubernetes mode is disabled")
			return
		}
		zones = len(a.kube.zones)
	case "preview":
		if r.URL.Path != "/api/validate" {
			writeError(w, 503, "Launch requires Kubernetes or in-process mode")
			return
		}
	default:
		writeError(w, 400, "Unknown execution mode")
		return
	}
	data, err := boundedRead(r.Body, maxScenario)
	if err != nil {
		writeError(w, 413, "Scenario exceeds 48 KiB")
		return
	}
	cfg, packed, err := prepareScenario(data, a.allowed, mode == "local", zones)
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
	if mode == "local" {
		result, err := a.local.launch(runCtx, cfg)
		switch {
		case errors.Is(err, errLocalBusy):
			writeError(w, 409, err.Error())
		case err != nil:
			writeError(w, 503, "In-process launcher is shutting down")
		default:
			writeJSON(w, 201, result)
		}
		return
	}
	deadline := int(cfg.Runtime.Duration.Seconds()) + 60
	var result run
	if zones > 0 {
		result, err = a.kube.launchZonal(r.Context(), name, packed, deadline)
	} else {
		result, err = a.kube.launch(r.Context(), name, packed, max(1, cfg.Runtime.TraceReplicas), deadline)
	}
	if err != nil {
		writeError(w, 502, "Could not create run: "+err.Error())
		return
	}
	writeJSON(w, 201, result)
}

func (a *app) runs(w http.ResponseWriter, r *http.Request) {
	runs := []run{}
	if a.kube != nil {
		var err error
		runs, err = a.kube.list(r.Context())
		if err != nil && a.local == nil {
			writeError(w, 502, "Could not list Kubernetes runs")
			return
		}
		if err != nil {
			w.Header().Set("X-Tstorm-Kubernetes-Unavailable", "true")
		}
	}
	if a.local != nil {
		runs = append(runs, a.local.list()...)
	}
	sort.Slice(runs, func(i, j int) bool { return runs[i].Created.After(runs[j].Created) })
	if runs == nil {
		runs = []run{}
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
	if a.local != nil && a.local.find(r.PathValue("name")) != nil {
		writeJSON(w, 200, []string{localPod})
		return
	}
	if pods, ok := a.ownedPods(w, r); ok {
		writeJSON(w, 200, pods)
	}
}

func (a *app) logs(w http.ResponseWriter, r *http.Request) {
	if a.local != nil {
		if entry := a.local.find(r.PathValue("name")); entry != nil {
			if r.PathValue("pod") != localPod {
				writeError(w, 404, "Log source not found")
				return
			}
			w.Header().Set("Content-Type", "text/plain; charset=utf-8")
			_, _ = w.Write(entry.logs.read())
			return
		}
	}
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
