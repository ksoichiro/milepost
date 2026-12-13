// Command stubclaude runs the scripted stand-in for claude. Tests build it
// with package stubbin so the stub child is not a race-instrumented copy of
// the test binary.
package main

import (
	"context"
	"os"

	"github.com/ksoichiro/milepost/internal/agent/stubclaude"
)

func main() {
	os.Exit(stubclaude.Run(context.Background(), os.Args[1:], os.Stdin, os.Stdout))
}
