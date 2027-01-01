// Command compat stores what runners, hosts, the CLI and the MCP server of
// today's protocol exchange with the server. See internal/compat.
package main

import (
	"flag"
	"fmt"
	"os"

	"github.com/ksoichiro/milepost/internal/compat"
)

func main() {
	dir := flag.String("dir", "internal/compat/snapshots", "directory of the snapshots")
	flag.Parse()
	today, err := compat.Today()
	if err == nil {
		err = compat.Update(*dir, today)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "compat:", err)
		os.Exit(1)
	}
}
