// Command openapi writes the OpenAPI document that the web UI generates its
// TypeScript types from.
package main

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"

	"github.com/ksoichiro/milepost/internal/server"
)

func main() {
	out := flag.String("out", "web/openapi.json", "output file")
	flag.Parse()
	// The fixed version keeps the committed file from changing on every commit.
	b, err := server.OpenAPIJSON("dev")
	if err == nil {
		err = os.MkdirAll(filepath.Dir(*out), 0o755)
	}
	if err == nil {
		err = os.WriteFile(*out, b, 0o644)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "openapi:", err)
		os.Exit(1)
	}
}
