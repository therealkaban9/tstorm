package metrics

import (
	"fmt"
	"mime"
	"net/http"
	"strconv"
	"strings"
	"sync/atomic"
)

type scrapeSnapshot struct {
	prometheus  []byte
	openMetrics []byte
}

// ScrapeHandler publishes immutable snapshots independently of scrape requests.
// Use a single publisher to preserve update order.
type ScrapeHandler struct {
	current atomic.Pointer[scrapeSnapshot]
}

// Publish replaces the served snapshot only after both encodings succeed.
func (s *ScrapeHandler) Publish(families []FamilySnapshot) error {
	return s.PublishBounded(families, 0)
}

// PublishBounded keeps the last snapshot if either payload exceeds maxBytes.
// A zero limit leaves the payload size to the caller's own bounds.
func (s *ScrapeHandler) PublishBounded(families []FamilySnapshot, maxBytes int64) error {
	prometheus, err := AppendText(nil, families, PrometheusText)
	if err != nil {
		return err
	}
	if maxBytes > 0 && int64(len(prometheus)) > maxBytes {
		return fmt.Errorf("scrape snapshot exceeds configured payload limit")
	}
	openMetrics, err := AppendText(nil, families, OpenMetricsText)
	if err != nil {
		return err
	}
	if maxBytes > 0 && int64(len(openMetrics)) > maxBytes {
		return fmt.Errorf("scrape snapshot exceeds configured payload limit")
	}
	s.current.Store(&scrapeSnapshot{prometheus: prometheus, openMetrics: openMetrics})
	return nil
}

func (s *ScrapeHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	w.Header().Set("Vary", "Accept")
	format, ok := negotiateText(strings.Join(r.Header.Values("Accept"), ","))
	if !ok {
		http.Error(w, "unsupported exposition format", http.StatusNotAcceptable)
		return
	}
	current := s.current.Load()
	if current == nil {
		http.Error(w, "metrics snapshot is not ready", http.StatusServiceUnavailable)
		return
	}
	contentType, payload := PrometheusContentType, current.prometheus
	if format == OpenMetricsText {
		contentType, payload = OpenMetricsContentType, current.openMetrics
	}
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Content-Length", strconv.Itoa(len(payload)))
	if r.Method == http.MethodHead {
		w.WriteHeader(http.StatusOK)
		return
	}
	_, _ = w.Write(payload) // Scrape clients may disconnect while reading.
}

type mediaPreference struct {
	pattern int
	quality float64
	matched bool
}

func negotiateText(accept string) (TextFormat, bool) {
	if strings.TrimSpace(accept) == "" {
		return PrometheusText, true
	}

	var prom, open mediaPreference
	for item := range strings.SplitSeq(accept, ",") {
		media, params, err := mime.ParseMediaType(item)
		if err != nil {
			continue
		}
		quality := 1.0
		if q := params["q"]; q != "" {
			quality, err = strconv.ParseFloat(q, 64)
			if err != nil || !(quality >= 0 && quality <= 1) {
				continue
			}
		}
		consider := func(pref *mediaPreference, kind, version string) {
			if params["version"] != "" && params["version"] != version {
				return
			}
			if params["charset"] != "" && !strings.EqualFold(params["charset"], "utf-8") {
				return
			}
			if escaping := params["escaping"]; escaping != "" && escaping != "allow-utf-8" && escaping != "underscores" {
				return
			}
			match := 0
			switch media {
			case kind:
				match = 2
			case strings.SplitN(kind, "/", 2)[0] + "/*":
				match = 1
			case "*/*":
			default:
				return
			}
			if !pref.matched || match > pref.pattern || (match == pref.pattern && quality > pref.quality) {
				*pref = mediaPreference{match, quality, true}
			}
		}
		consider(&prom, "text/plain", "0.0.4")
		consider(&open, "application/openmetrics-text", "1.0.0")
	}
	if open.quality > prom.quality || (open.quality > 0 && open.quality == prom.quality && open.pattern > prom.pattern) {
		return OpenMetricsText, true
	}
	return PrometheusText, prom.quality > 0
}
