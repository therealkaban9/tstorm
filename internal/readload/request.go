package readload

import (
	"encoding/hex"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// Query describes a request to a backend's HTTP query API.
type Query struct {
	Backend, URL, Expression, TraceID string
	Lookback                          time.Duration
	Limit                             int
}

func (q Query) prepare() (*queryRequest, error) {
	base, err := url.Parse(q.URL)
	if err != nil || base.Hostname() == "" || (base.Scheme != "http" && base.Scheme != "https") ||
		base.User != nil || base.RawQuery != "" || base.ForceQuery || base.Fragment != "" {
		return nil, errors.New("url must be an HTTP(S) base URL without credentials, query or fragment")
	}
	if q.TraceID != "" {
		_, err := hex.DecodeString(q.TraceID)
		if err != nil || (len(q.TraceID) != 16 && len(q.TraceID) != 32) {
			return nil, errors.New("trace-id must be 16 or 32 hexadecimal characters")
		}
		if q.Backend != "tempo" && q.Backend != "victoriatraces" {
			return nil, errors.New("trace-id requires tempo or victoriatraces")
		}
		if q.Expression != "" {
			return nil, errors.New("specify either query or trace-id")
		}
	} else if strings.TrimSpace(q.Expression) == "" {
		return nil, errors.New("query or trace-id is required")
	}

	request := &queryRequest{params: make(url.Values), lookback: q.Lookback}
	var path string
	switch q.Backend {
	case "prometheus", "victoriametrics":
		path = "api/v1/query"
		request.params.Set("query", q.Expression)
	case "victorialogs":
		path = "select/logsql/query"
		request.window = logWindow
		request.params.Set("query", q.Expression)
	case "tempo", "victoriatraces":
		if q.TraceID != "" {
			path = "api/v2/traces/" + q.TraceID
			if q.Backend == "victoriatraces" {
				path = "select/jaeger/api/traces/" + q.TraceID
			}
			break
		}
		path = "api/search"
		if q.Backend == "victoriatraces" {
			path = "select/tempo/" + path
		}
		request.window = traceWindow
		request.params.Set("q", q.Expression)
	default:
		return nil, errors.New("backend must be prometheus, victoriametrics, victorialogs, tempo or victoriatraces")
	}
	if request.window != noWindow {
		if q.Lookback < time.Second || q.Limit < 1 {
			return nil, errors.New("search requires a lookback of at least 1s and a positive limit")
		}
		request.params.Set("limit", strconv.Itoa(q.Limit))
	}
	if base.Path == "" {
		base.Path = "/"
	}
	request.endpoint = *base.JoinPath(path)
	return request, nil
}

type windowType int

const (
	noWindow windowType = iota
	logWindow
	traceWindow
)

type queryRequest struct {
	endpoint url.URL
	params   url.Values
	window   windowType
	lookback time.Duration
}

func (q *queryRequest) newRequest(now time.Time) *http.Request {
	req := &http.Request{Method: http.MethodGet, Header: make(http.Header)}
	endpoint := q.endpoint
	params := q.params
	if q.window != noWindow {
		params = make(url.Values, len(q.params)+2)
		for key, values := range q.params {
			params[key] = values
		}
		start := now.Add(-q.lookback)
		if q.window == logWindow {
			params.Set("start", start.UTC().Format(time.RFC3339Nano))
			params.Set("end", now.UTC().Format(time.RFC3339Nano))
		} else {
			params.Set("start", strconv.FormatInt(start.Unix(), 10))
			params.Set("end", strconv.FormatInt(now.Unix(), 10))
		}
	}
	endpoint.RawQuery = params.Encode()
	req.URL = &endpoint
	req.Header.Set("Accept", "application/json")
	return req
}
