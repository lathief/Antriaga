// @title Antriaga API
// @version 1.0
// @description Distributed background job processing API.
// @BasePath /api/v1
// @schemes http https
// @securityDefinitions.apikey ApiKeyAuth
// @in header
// @name X-API-Key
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

	if err := bootstrap.RunAPI(ctx); err != nil {
		fmt.Fprintf(os.Stderr, "antriaga api error: %v\n", err)
		os.Exit(1)
	}
}
