package observability

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/pprof"
	"path"
	"strings"
	"sync/atomic"
	"time"

	"tstorm/internal/config"
)

type Observers struct {
	servers []*http.Server
	ready   atomic.Bool
}

func Validate(settings config.Observability) error {
	if settings.Metrics.Enabled {
		p := settings.Metrics.Path
		if p != "" && (p == "/" || !strings.HasPrefix(p, "/") || path.Clean(p) != p || strings.ContainsAny(p, " {}%\t\n") || p == "/healthz" || p == "/readyz" || strings.HasPrefix(p, "/debug/pprof")) {
			return fmt.Errorf("invalid internal metrics path")
		}
	}
	for _, s := range []config.Server{settings.Metrics, settings.Health, settings.Pprof} {
		if s.Enabled && s.Listen != "" {
			if _, _, err := net.SplitHostPort(s.Listen); err != nil {
				return fmt.Errorf("invalid observability listen address")
			}
		}
	}
	return nil
}

// Start opens configured administrative listeners before workload execution.
func Start(ctx context.Context, settings config.Observability, registry *Registry) (*Observers, error) {
	if err := Validate(settings); err != nil {
		return nil, err
	}
	o := &Observers{}
	muxes := make(map[string]*http.ServeMux)
	at := func(addr string) *http.ServeMux {
		mux := muxes[addr]
		if mux == nil {
			mux = http.NewServeMux()
			muxes[addr] = mux
		}
		return mux
	}
	metricsAddress := settings.Metrics.Listen
	if metricsAddress == "" {
		metricsAddress = "127.0.0.1:9090"
	}
	if settings.Metrics.Enabled {
		p := settings.Metrics.Path
		if p == "" {
			p = "/metrics"
		}
		at(metricsAddress).HandleFunc("GET "+p, func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
			_ = registry.Write(w) // Client disconnects do not affect the workload.
		})
	}
	if settings.Health.Enabled {
		addr := settings.Health.Listen
		if addr == "" {
			addr = metricsAddress
		}
		mux := at(addr)
		mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) })
		mux.HandleFunc("GET /readyz", func(w http.ResponseWriter, r *http.Request) {
			if !o.ready.Load() {
				http.Error(w, "not ready", http.StatusServiceUnavailable)
				return
			}
			w.WriteHeader(http.StatusNoContent)
		})
	}
	if settings.Pprof.Enabled {
		addr := settings.Pprof.Listen
		if addr == "" {
			addr = "127.0.0.1:6060"
		}
		mux := at(addr)
		mux.HandleFunc("GET /debug/pprof/", pprof.Index)
		mux.HandleFunc("GET /debug/pprof/profile", pprof.Profile)
		mux.HandleFunc("GET /debug/pprof/cmdline", pprof.Cmdline)
		mux.HandleFunc("GET /debug/pprof/symbol", pprof.Symbol)
		mux.HandleFunc("GET /debug/pprof/trace", pprof.Trace)
	}
	for addr, mux := range muxes {
		l, err := (&net.ListenConfig{}).Listen(ctx, "tcp", addr)
		if err != nil {
			for _, server := range o.servers {
				_ = server.Close()
			}
			return nil, fmt.Errorf("open observability listener: %w", err)
		}
		server := &http.Server{Addr: l.Addr().String(), Handler: mux, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 5 * time.Second, WriteTimeout: 2 * time.Minute, IdleTimeout: 30 * time.Second}
		o.servers = append(o.servers, server)
		go func() { _ = server.Serve(l) }() // Shutdown closes the owned listener.
	}
	o.ready.Store(true)
	return o, nil
}

func (o *Observers) Close(ctx context.Context) error {
	o.ready.Store(false)
	var failures []error
	for _, server := range o.servers {
		if err := server.Shutdown(ctx); err != nil {
			failures = append(failures, err, server.Close())
		}
	}
	return errors.Join(failures...)
}
