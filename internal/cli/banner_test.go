package cli

import (
	"strings"
	"testing"
)

func TestStartupBannerIsPrintableASCII(t *testing.T) {
	width := 0
	for _, line := range strings.Split(strings.TrimSuffix(startupBanner, "\n"), "\n") {
		width = max(width, len(line))
		for _, character := range line {
			if character < ' ' || character > '~' {
				t.Fatalf("unexpected character in the startup banner: %U", character)
			}
		}
	}
	if width != bannerWidth {
		t.Fatalf("banner width = %d, want %d", width, bannerWidth)
	}
}

func TestNoBannerEnvironment(t *testing.T) {
	t.Setenv("TSTORM_NO_BANNER", "1")
	if !noBannerByDefault() {
		t.Fatal("expected environment to disable startup artwork")
	}
}
