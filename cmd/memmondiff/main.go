package main

import (
	"os"

	"github.com/vimkim/cubrid-memmondiff/internal/cli"
)

var version = "dev"

func main() {
	os.Exit(cli.Execute(version, os.Args[1:], os.Stdout, os.Stderr, isTerminal()))
}

func isTerminal() bool {
	if info, err := os.Stdout.Stat(); err == nil {
		return (info.Mode() & os.ModeCharDevice) != 0
	}
	return false
}
