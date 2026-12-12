// Command rail runs YAML-defined pipelines of shell and CLI-agent stages.
package main

import (
	"os"

	"github.com/abellagonzalo/rail/internal/cli"
)

func main() {
	os.Exit(cli.Main(os.Args[1:], os.Environ(), cli.Stdio{In: os.Stdin, Out: os.Stdout, Err: os.Stderr}))
}
