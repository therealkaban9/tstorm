//go:build integration

package exporter

import (
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	logs "go.opentelemetry.io/proto/otlp/collector/logs/v1"
	"google.golang.org/protobuf/proto"
)

func TestOTLPHTTPPartialSuccess(t *testing.T) {
	response, err := proto.Marshal(&logs.ExportLogsServiceResponse{
		PartialSuccess: &logs.ExportLogsPartialSuccess{RejectedLogRecords: 1},
	})
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		data, err := io.ReadAll(r.Body)
		var req logs.ExportLogsServiceRequest
		if err != nil || r.Header.Get("Content-Type") != "application/x-protobuf" || r.URL.Path != "/v1/logs" ||
			proto.Unmarshal(data, &req) != nil || len(req.GetResourceLogs()) != 1 {
			http.Error(w, "invalid request", 400)
			return
		}
		w.Header().Set("Content-Type", "application/x-protobuf")
		_, _ = w.Write(response)
	}))
	defer server.Close()
	client, err := NewOTLPHTTP(httpOptions(server.URL+"/v1/logs"), 1024)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = client.Close(t.Context()) }()
	got, err := client.SendLogs(t.Context(), fixtureLogs(3, "otlp fixture"), 3)
	if err != nil || got.Accepted != 2 || got.Rejected != 1 || got.Unknown != 0 || got.Bytes == 0 {
		t.Fatalf("export = %+v, %v", got, err)
	}
	small := httpOptions(server.URL + "/v1/logs")
	small.MaxResponseBytes = 1
	bounded, err := NewOTLPHTTP(small, 1024)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = bounded.Close(t.Context()) }()
	got, err = bounded.SendLogs(t.Context(), fixtureLogs(3, "otlp fixture"), 3)
	if err == nil || got.Unknown != 3 || got.Accepted != 0 {
		t.Fatalf("truncated acknowledgement = %+v, %v", got, err)
	}
}
