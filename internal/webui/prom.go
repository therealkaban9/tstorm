package webui

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

type series struct {
	Metric map[string]string   `json:"metric"`
	Values [][]json.RawMessage `json:"values"`
}

func (a *app) query(ctx context.Context, expr string, now time.Time) ([]series, error) {
	q := url.Values{"query": {expr}, "start": {strconv.FormatInt(now.Add(-30*time.Minute).Unix(), 10)}, "end": {strconv.FormatInt(now.Unix(), 10)}, "step": {"15"}}
	req, err := http.NewRequestWithContext(ctx, "GET", strings.TrimRight(a.options.Prometheus, "/")+"/api/v1/query_range?"+q.Encode(), nil)
	if err != nil {
		return nil, err
	}
	if a.options.PrometheusToken != "" {
		req.Header.Set("Authorization", "Bearer "+a.options.PrometheusToken)
	}
	resp, err := a.prom.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }() // Response read errors are handled below.
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("unexpected Prometheus response HTTP %d", resp.StatusCode)
	}
	data, err := boundedRead(resp.Body, 2<<20)
	if err != nil {
		return nil, err
	}
	var result struct {
		Status string `json:"status"`
		Data   struct {
			Result []series `json:"result"`
		} `json:"data"`
	}
	if err := json.Unmarshal(data, &result); err != nil {
		return nil, err
	}
	if result.Status != "success" {
		return nil, fmt.Errorf("query failed in Prometheus")
	}
	return result.Data.Result, nil
}

func (a *app) metrics(w http.ResponseWriter, r *http.Request) {
	if a.local != nil {
		if entry := a.local.find(r.PathValue("name")); entry != nil {
			data, err := a.local.metrics(entry)
			if err != nil {
				writeError(w, 500, "Could not encode in-process metrics")
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write(data)
			return
		}
	}
	pods, ok := a.ownedPods(w, r)
	if !ok {
		return
	}
	if a.options.Prometheus == "" {
		writeError(w, 503, "Prometheus is not configured")
		return
	}
	result := map[string][]series{}
	if len(pods) == 0 {
		writeJSON(w, 200, result)
		return
	}
	for i, pod := range pods {
		pods[i] = regexp.QuoteMeta(pod)
	}
	scope := fmt.Sprintf(`namespace=%q,pod=~%q`, a.kube.namespace, strings.Join(pods, "|"))
	queries := map[string]string{
		"generated": "sum by (signal) (rate(tstorm_generated_total{" + scope + "}[1m]))",
		"scheduled": "sum by (signal) (rate(tstorm_scheduled_total{" + scope + "}[1m]))",
		"dropped":   "sum by (signal) (rate(tstorm_dropped_total{" + scope + "}[1m]))",
		"cpu":       `sum(rate(container_cpu_usage_seconds_total{` + scope + `,container="generator"}[1m]))`,
		"memory":    `sum(container_memory_working_set_bytes{` + scope + `,container="generator"})`,
	}
	now := time.Now()
	for name, query := range queries {
		values, err := a.query(r.Context(), query, now)
		if err != nil {
			writeError(w, 502, "Could not query Prometheus")
			return
		}
		result[name] = values
	}
	writeJSON(w, 200, result)
}
