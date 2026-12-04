package cli

import (
	_ "embed"
	"io"
	"os"
	"strconv"

	"github.com/spf13/cobra"
	"golang.org/x/term"
)

//go:embed art/splash.ans
var colorBanner string

//go:embed art/splash.txt
var plainBanner string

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
	if width, _, err := term.GetSize(fd); err == nil && width > 0 && width < 34 {
		return
	}
	_, _ = io.WriteString(stderr, terminalBanner(os.Getenv("TERM"), os.Getenv("NO_COLOR")))
}

func terminalBanner(terminal, noColor string) string {
	if noColor != "" || terminal == "" || terminal == "dumb" {
		return plainBanner
	}
	return colorBanner
}
