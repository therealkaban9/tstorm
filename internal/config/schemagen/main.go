package main

import (
	"fmt"
	"os"

	"tstorm/internal/config"
)

func main() {
	data, err := config.Schema()
	if err == nil {
		_, err = fmt.Fprintln(os.Stdout, string(data))
	}
	if err != nil {
		_, _ = fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
