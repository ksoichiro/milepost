package main

import (
	"os"

	"github.com/ksoichiro/milepost/internal/cli"
)

func main() {
	if err := cli.Execute(); err != nil {
		os.Exit(cli.ExitCode(err))
	}
}
