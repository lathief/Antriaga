package main

import (
	"context"
	"fmt"
	"os"

	"github.com/lathief/Antriaga/internal/bootstrap"
)

func main() {
	if err := bootstrap.RunAdmin(context.Background(), os.Args[1:], os.Stdout, os.Stderr); err != nil {
		fmt.Fprintf(os.Stderr, "antriaga-admin error: %v\n", err)
		os.Exit(1)
	}
}
