package cli

import (
	_ "embed"
	"io"
	"os"
	"strconv"

	"github.com/spf13/cobra"
	"golang.org/x/term"
)

const bannerWidth = 50

//go:embed art/splash.txt
var startupBanner string

func noBannerByDefault() bool {
	disabled, _ := strconv.ParseBool(os.Getenv("TSTORM_NO_BANNER"))
	return disabled
}

func showBanner(cmd *cobra.Command, logFormat string) {
	disabled, err := cmd.Flags().GetBool("no-banner")
	if err != nil || disabled || logFormat == "json" {
		return
	}
	stderr, ok := cmd.ErrOrStderr().(*os.File)
	if !ok {
		return
	}
	fd := int(stderr.Fd())
	if !term.IsTerminal(fd) {
		return
	}
	if width, _, err := term.GetSize(fd); err == nil && width > 0 && width < bannerWidth {
		return
	}
	_, _ = io.WriteString(stderr, startupBanner)
}
