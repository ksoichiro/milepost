package main

import (
	"os"

	"github.com/ksoichiro/milepost/internal/cli"
	"github.com/ksoichiro/milepost/internal/legacyenv"
)

func main() {
	legacyenv.Migrate()
	if err := cli.Execute(); err != nil {
		os.Exit(1)
	}
}
