package main

import (
	"context"
	"flag"
	"io"
	"os"
	"os/signal"
	"syscall"

	"github.com/kroticw/fleetdeck/internal/mcpbridge"
)

func mcpCommand(args []string) error {
	fs := flag.NewFlagSet("mcp", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	socketFlag := fs.String("socket", "", "panel MCP Unix domain socket path")
	if err := fs.Parse(args); err != nil {
		return err
	}
	sock := *socketFlag
	if sock == "" {
		sock = os.Getenv(mcpbridge.EnvSocket)
	}
	grant := os.Getenv(mcpbridge.EnvGrant)
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	return mcpbridge.ServeStdio(ctx, sock, grant, os.Stdin, os.Stdout)
}
