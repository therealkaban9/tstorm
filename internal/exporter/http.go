package exporter

import (
	"bytes"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"tstorm/internal/engine"
)

var ErrHTTPResponseLimit = errors.New("HTTP response exceeds configured body limit")

// HTTPOptions configures one explicitly addressed ingestion endpoint.
type HTTPOptions struct {
	Endpoint         string
	Timeout          time.Duration
	DialTimeout      time.Duration
	IdleTimeout      time.Duration
	MaxInFlight      int
	MaxResponseBytes int64
	Header           http.Header
	TLSConfig        *tls.Config
	HTTP2            bool
	DisableReuse     bool
}

// HTTPStatus reports the status without logging a potentially sensitive response body.
type HTTPStatus struct {
	Code       int
	RetryAfter string
}

func (e *HTTPStatus) Error() string { return fmt.Sprintf("export HTTP status %d", e.Code) }

// HTTP shares a transport across export workers. Header and payload bytes
// must remain immutable during each call to Send.
type HTTP struct {
	endpoint    string
	header      http.Header
	client      *http.Client
	slots       chan struct{}
	maxResponse int64
	timeout     time.Duration
}

func NewHTTP(options HTTPOptions) (*HTTP, error) {
	endpoint, err := url.Parse(options.Endpoint)
	if err != nil || endpoint.Hostname() == "" || endpoint.User != nil || endpoint.Fragment != "" ||
		(endpoint.Scheme != "http" && endpoint.Scheme != "https") {
		return nil, errors.New("invalid HTTP export endpoint")
	}
	if options.Timeout <= 0 || options.DialTimeout <= 0 || options.IdleTimeout <= 0 ||
		options.MaxInFlight <= 0 || options.MaxResponseBytes <= 0 || options.MaxResponseBytes == math.MaxInt64 {
		return nil, errors.New("invalid HTTP timeouts, concurrency or response limit")
	}
	if endpoint.Scheme == "http" {
		for name := range options.Header {
			if strings.EqualFold(name, "authorization") || strings.EqualFold(name, "cookie") {
				return nil, errors.New("HTTP credentials require TLS")
			}
		}
	}
	protocols := &http.Protocols{}
	protocols.SetHTTP1(true)
	protocols.SetHTTP2(options.HTTP2)
	transport := &http.Transport{
		DialContext:           (&net.Dialer{Timeout: options.DialTimeout}).DialContext,
		Protocols:             protocols,
		DisableKeepAlives:     options.DisableReuse,
		DisableCompression:    true,
		MaxConnsPerHost:       options.MaxInFlight,
		MaxIdleConnsPerHost:   options.MaxInFlight,
		MaxIdleConns:          options.MaxInFlight,
		IdleConnTimeout:       options.IdleTimeout,
		TLSHandshakeTimeout:   options.DialTimeout,
		ResponseHeaderTimeout: options.Timeout,
	}
	if options.TLSConfig != nil {
		transport.TLSClientConfig = options.TLSConfig.Clone()
	}
	return &HTTP{
		endpoint:    endpoint.String(),
		header:      options.Header.Clone(),
		slots:       make(chan struct{}, options.MaxInFlight),
		maxResponse: options.MaxResponseBytes,
		timeout:     options.Timeout,
		client: &http.Client{
			Transport: transport,
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		},
	}, nil
}

// Send reports transport success separately from record acknowledgement.
// An HTTP success status alone leaves all record outcomes Unknown.
func (h *HTTP) Send(ctx context.Context, payload []byte, count int) (engine.ExportResult, error) {
	waitCtx, cancel := context.WithTimeout(ctx, h.timeout)
	defer cancel()
	select {
	case h.slots <- struct{}{}:
		defer func() { <-h.slots }()
	case <-waitCtx.Done():
		return engine.ExportResult{}, waitCtx.Err()
	}
	request, err := http.NewRequestWithContext(waitCtx, http.MethodPost, h.endpoint, bytes.NewReader(payload))
	if err != nil {
		return engine.ExportResult{}, errors.New("build HTTP export request")
	}
	request.Header = h.header
	response, err := h.client.Do(request)
	result := engine.ExportResult{Unknown: count}
	if err != nil {
		// Avoid echoing the endpoint query in net/http's url.Error.
		var requestErr *url.Error
		if errors.As(err, &requestErr) {
			err = requestErr.Err
		}
		return result, fmt.Errorf("send HTTP export request: %w", err)
	}

	// Count encoded request bytes for exchanges returning a response.
	result.Bytes = int64(len(payload))
	read, readErr := io.Copy(io.Discard, io.LimitReader(response.Body, h.maxResponse+1))
	closeErr := response.Body.Close()
	var statusErr error
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		statusErr = &HTTPStatus{Code: response.StatusCode, RetryAfter: response.Header.Get("Retry-After")}
	}
	var limitErr error
	if read > h.maxResponse {
		limitErr = ErrHTTPResponseLimit
	}
	return result, errors.Join(statusErr, readErr, closeErr, limitErr)
}

func (h *HTTP) Close(context.Context) error {
	h.client.CloseIdleConnections()
	return nil
}
