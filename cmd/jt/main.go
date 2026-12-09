package main

import (
	"fmt"
	"os"

	"github.com/imeelinew/just-todo/internal/cli"
	"github.com/imeelinew/just-todo/internal/mcp"
	"github.com/imeelinew/just-todo/internal/store"
	"github.com/imeelinew/just-todo/internal/tui"
)

func main() {
	st, err := store.Open("")
	if err != nil {
		fmt.Fprintf(os.Stderr, "jt: %v\n", err)
		os.Exit(1)
	}

	args := os.Args[1:]
	if len(args) == 0 {
		if err := tui.Run(st); err != nil {
			fmt.Fprintf(os.Stderr, "jt: %v\n", err)
			os.Exit(1)
		}
		return
	}

	if args[0] == "mcp" {
		if err := mcp.ServeStdio(st, os.Stdin, os.Stdout); err != nil {
			fmt.Fprintf(os.Stderr, "jt mcp: %v\n", err)
			os.Exit(1)
		}
		return
	}

	code := cli.Run(st, args, os.Stdout, os.Stderr)
	os.Exit(code)
}
