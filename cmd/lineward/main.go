// Command lineward attributes AI-assisted code and enforces human review.
package main

import (
	"os"

	"github.com/Breaktroughf1/lineward/internal/cli"
)

func main() {
	os.Exit(cli.Run(os.Args[1:], cli.Env{Stdin: os.Stdin, Stdout: os.Stdout, Stderr: os.Stderr}))
}
