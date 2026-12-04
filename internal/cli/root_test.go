package cli

import (
	"bytes"
	"strings"
	"testing"
)

func TestRun(t *testing.T) {
	tests := []struct {
		name       string
		args       []string
		exit       int
		wantOut    string
		wantStderr string
	}{
		{name: "root help", args: []string{}, wantOut: "Available Commands:"},
		{name: "help flag", args: []string{"--help"}, wantOut: "Generate synthetic observability data"},
		{name: "version flag", args: []string{"--version"}, wantOut: "tstorm v0.1.0\n"},
		{name: "version command", args: []string{"version"}, wantOut: "tstorm v0.1.0 (commit abc123)\n"},
		{name: "profiles", args: []string{"list", "profiles"}, wantOut: "composite\nconstant\nramp\nrandom\nsine\nsoak\nspike\nstaircase\n"},
		{name: "completion", args: []string{"completion", "bash"}, wantOut: "bash completion"},
		{name: "unknown command", args: []string{"bogus"}, exit: 1, wantStderr: "unknown command"},
		{name: "unknown flag", args: []string{"--bogus"}, exit: 1, wantStderr: "unknown flag"},
		{name: "version rejects args", args: []string{"version", "extra"}, exit: 1, wantStderr: "unknown command"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var out, stderr bytes.Buffer
			code := Run(t.Context(), tt.args, &out, &stderr, BuildInfo{Version: "v0.1.0", Commit: "abc123"})
			if code != tt.exit {
				t.Errorf("exit = %d, want %d", code, tt.exit)
			}
			assertOutput(t, "stdout", out.String(), tt.wantOut)
			assertOutput(t, "stderr", stderr.String(), tt.wantStderr)
		})
	}
}

func assertOutput(t *testing.T, stream, got, want string) {
	t.Helper()
	if (want == "" && got != "") || !strings.Contains(got, want) {
		t.Errorf("%s = %q, want substring %q", stream, got, want)
	}
}

func TestPreviewAndOfflineBenchmark(t *testing.T) {
	cases := []struct {
		args     []string
		contains string
	}{
		{[]string{"inspect", "payload", "--config", "../../configs/examples/logs-victorialogs.yaml", "--count", "2"}, "\"sequence\":1"},
		{[]string{"benchmark", "metrics", "--config", "../../configs/examples/remote-write.yaml", "--duration", "10ms"}, "\"accepted_samples\":1"},
		{[]string{"list", "span-providers"}, "postgresql"},
	}
	for _, tc := range cases {
		var stdout, stderr bytes.Buffer
		if code := Run(t.Context(), tc.args, &stdout, &stderr, BuildInfo{Version: "test"}); code != 0 || !strings.Contains(stdout.String(), tc.contains) {
			t.Fatalf("run %v: code=%d stdout=%s stderr=%s", tc.args, code, &stdout, &stderr)
		}
	}
}
