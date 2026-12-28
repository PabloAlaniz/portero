// Command portero es la CLI del scraper.
package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"github.com/pabloalaniz/portero/internal/ports"
	"github.com/pabloalaniz/portero/internal/usecase"
)

func main() { os.Exit(run()) }

// run ejecuta la CLI y devuelve el código de salida; separado de main para
// que los defers corran antes de os.Exit.
func run() int {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := newRootCmd().ExecuteContext(ctx); err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		return exitCode(err)
	}
	return 0
}

// Códigos de salida.
const (
	exitError    = 1
	exitBlocked  = 3   // anti-bot (challenge de Cloudflare)
	exitDrift    = 4   // doctor: cambió la estructura de la fuente
	exitCanceled = 130 // Ctrl-C
)

// exitCode traduce el error a un código de salida.
func exitCode(err error) int {
	switch {
	case ports.IsChallenge(err), errors.Is(err, usecase.ErrCrawlAborted):
		return exitBlocked
	case errors.Is(err, usecase.ErrDrift):
		return exitDrift
	case errors.Is(err, context.Canceled):
		return exitCanceled
	}
	return exitError
}
