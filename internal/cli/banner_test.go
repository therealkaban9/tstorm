package cli

import (
	"strings"
	"testing"
)

func TestStartupBannerIsPrintableASCII(t *testing.T) {
	for _, spec := range []struct {
		art   string
		width int
	}{{startupBanner, bannerWidth}, {wideStartupBanner, wideBannerWidth}} {
		width := 0
		for _, line := range strings.Split(strings.TrimSuffix(spec.art, "\n"), "\n") {
			width = max(width, len(line))
			for _, character := range line {
				if character < ' ' || character > '~' {
					t.Fatalf("unexpected character in the startup banner: %U", character)
				}
			}
		}
		if width != spec.width {
			t.Fatalf("banner width = %d, want %d", width, spec.width)
		}
	}
}

func TestSelectStartupBanner(t *testing.T) {
	for _, spec := range []struct {
		width int
		want  string
	}{
		{0, startupBanner}, {49, ""}, {50, startupBanner}, {72, startupBanner}, {73, wideStartupBanner}, {80, wideStartupBanner},
	} {
		if got := selectStartupBanner(spec.width); got != spec.want {
			t.Errorf("unexpected banner for %d columns", spec.width)
		}
	}
}

func TestNoBannerEnvironment(t *testing.T) {
	t.Setenv("TSTORM_NO_BANNER", "1")
	if !noBannerByDefault() {
		t.Fatal("expected environment to disable startup artwork")
	}
}
