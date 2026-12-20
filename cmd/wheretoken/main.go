package main

import (
	"os"
	"runtime"
	"runtime/debug"

	"github.com/mattn/go-isatty"
	"github.com/rainhuang0220/whereToken/internal/cli"
)

// set by goreleaser / -ldflags
var version = "dev"

func main() {
	// Apply a soft GC budget and limit CPU parallelism only to the private
	// worker process. Respect explicit runtime settings and leave the report,
	// shared library and interactive scan paths alone.
	if len(os.Args) >= 4 && os.Args[1] == "sync" && os.Args[2] == "auto" && (os.Args[3] == "tick" || os.Args[3] == "check") {
		if os.Getenv("GOMEMLIMIT") == "" {
			debug.SetMemoryLimit(512 << 20)
		}
		if os.Getenv("GOMAXPROCS") == "" && runtime.GOMAXPROCS(0) > 2 {
			runtime.GOMAXPROCS(2)
		}
	}
	app := cli.App{
		Args:      os.Args[1:],
		Stdout:    os.Stdout,
		Stderr:    os.Stderr,
		Version:   cli.ResolveVersion(version),
		StdoutTTY: isatty.IsTerminal(os.Stdout.Fd()),
		StderrTTY: isatty.IsTerminal(os.Stderr.Fd()),
	}
	os.Exit(app.Run())
}
