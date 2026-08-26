package main

import (
	"context"
	"net/http"
	"os"
	"runtime/debug"

	"github.com/splunk/scts/internal/scts"
)

func main() {
	version := "(unknown)"
	if buildInfo, ok := debug.ReadBuildInfo(); ok {
		version = buildInfo.Main.Version
	}

	code := scts.Run(
		context.Background(),
		version,
		os.Args,
		os.Stdin,
		os.Stdout,
		os.Stderr,
		http.DefaultClient,
	)
	os.Exit(code)
}
