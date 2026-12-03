package main

import (
	"context"
	"os"
	"os/signal"
	"runtime/debug"
	"syscall"

	"tstorm/internal/cli"
)

var (
	version = "dev"
	commit  = ""
)

func main() {
	os.Exit(run())
}

func run() int {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	build := cli.BuildInfo{Version: version, Commit: commit}
	if build.Commit == "" {
		build.Commit = "unknown"
		if info, ok := debug.ReadBuildInfo(); ok {
			for _, setting := range info.Settings {
				if setting.Key == "vcs.revision" {
					build.Commit = setting.Value
					break
				}
			}
		}
	}
	return cli.Run(ctx, os.Args[1:], os.Stdout, os.Stderr, build)
}
