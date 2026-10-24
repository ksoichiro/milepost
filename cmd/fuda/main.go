package main

import (
	"os"

	"github.com/ksoichiro/fuda/internal/cli"
)

func main() {
	if err := cli.Execute(); err != nil {
		os.Exit(1)
	}
}
