package cli

import (
	"strings"
	"testing"
)

func TestTerminalBanner(t *testing.T) {
	for _, tc := range []struct {
		name, terminal, noColor string
		wantANSI                bool
	}{
		{name: "color terminal", terminal: "xterm-256color", wantANSI: true},
		{name: "NO_COLOR", terminal: "xterm-256color", noColor: "1"},
		{name: "dumb terminal", terminal: "dumb"},
		{name: "unknown terminal"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			banner := terminalBanner(tc.terminal, tc.noColor)
			if strings.Contains(banner, "\x1b[") != tc.wantANSI || strings.Count(banner, "\n") != 17 {
				t.Fatal("unexpected startup artwork format")
			}
		})
	}
}

func TestNoBannerEnvironment(t *testing.T) {
	t.Setenv("TSTORM_NO_BANNER", "1")
	if !noBannerByDefault() {
		t.Fatal("expected environment to disable startup artwork")
	}
}
