package main

import (
	"context"
	"os"
	"os/signal"
	"syscall"
)

func main() {
	exitCode := func() int {
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer stop()
		return runCLI(ctx, os.Args[1:], os.Stdout, os.Stderr, systemDependencies())
	}()
	os.Exit(exitCode)
}
