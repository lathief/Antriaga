package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"github.com/lathief/Antriaga/internal/bootstrap"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if err := bootstrap.RunMaintenance(ctx); err != nil {
		fmt.Fprintf(os.Stderr, "antriaga maintenance error: %v\n", err)
		os.Exit(1)
	}
}
