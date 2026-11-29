package main

import (
	"os"

	"github.com/FlowingSPDG/grok-discord-post/internal/cli"
)

func main() {
	os.Exit(cli.Run(os.Args[1:], os.Getenv, os.Stdin, os.Stdout, os.Stderr))
}
