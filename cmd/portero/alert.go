package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"time"

	"github.com/spf13/cobra"

	"github.com/pabloalaniz/portero/internal/app"
	"github.com/pabloalaniz/portero/internal/domain"
	"github.com/pabloalaniz/portero/internal/ports"
	"github.com/pabloalaniz/portero/internal/usecase"
)

// Variables de entorno de los avisos de operación (zona que falla, backup
// atrasado). Los secretos van por entorno, nunca por flags.
const (
	envAlertTelegramToken = "PORTERO_ALERT_TELEGRAM_TOKEN" //nolint:gosec // G101: es el nombre de la variable, no el token
	envAlertTelegramChat  = "PORTERO_ALERT_TELEGRAM_CHAT"
	// envAlertTelegramAPI es opcional: un Bot API server propio (o el de los tests).
	envAlertTelegramAPI = "PORTERO_ALERT_TELEGRAM_API"
)

// opsNotifiers arma los canales de operación: siempre la salida (queda en
// los logs del contenedor) y Telegram si están sus variables.
func opsNotifiers(w io.Writer) ([]ports.OpsNotifier, error) {
	out := []ports.OpsNotifier{}
	std, err := app.NewNotifier("stdout", nil, w)
	if err != nil {
		return nil, err
	}
	if o, ok := std.(ports.OpsNotifier); ok {
		out = append(out, o)
	}
	token, chat := os.Getenv(envAlertTelegramToken), os.Getenv(envAlertTelegramChat)
	switch {
	case token == "" && chat == "":
		return out, nil
	case token == "" || chat == "":
		return nil, fmt.Errorf("avisos por Telegram: faltan %s y %s (las dos)", envAlertTelegramToken, envAlertTelegramChat)
	}
	tg, err := app.NewNotifier("telegram", map[string]string{
		"token": token, "chat_id": chat, "api_url": os.Getenv(envAlertTelegramAPI),
	}, w)
	if err != nil {
		return nil, err
	}
	o, ok := tg.(ports.OpsNotifier)
	if !ok {
		return nil, errors.New("el canal telegram no admite avisos de operación")
	}
	return append(out, o), nil
}

func newAlertCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "alert",
		Short: "Avisos de operación del servidor (zona que falla, backup atrasado)",
		Long: `serve avisa cuando una unidad de cobertura falla o queda bloqueada varias veces
seguidas (--alert-after, default 3), cuando se recupera y cuando el último
backup es demasiado viejo (--backup-dir, --backup-max-age).

Los avisos van siempre a la salida (logs) y además a Telegram si están
` + envAlertTelegramToken + ` y ` + envAlertTelegramChat + `.`,
	}
	cmd.AddCommand(&cobra.Command{
		Use:   "test",
		Short: "Manda un aviso de prueba por los canales configurados",
		RunE: func(cmd *cobra.Command, _ []string) error {
			ns, err := opsNotifiers(cmd.OutOrStdout())
			if err != nil {
				return err
			}
			if len(ns) == 1 {
				fmt.Fprintf(cmd.ErrOrStderr(), "solo salida estándar: definí %s y %s para Telegram\n", envAlertTelegramToken, envAlertTelegramChat)
			}
			var errs []error
			for _, n := range ns {
				if err := n.NotifyOps(cmd.Context(), domain.OpsEvent{Kind: domain.OpsTest, At: time.Now()}); err != nil {
					errs = append(errs, fmt.Errorf("%s: %w", n.Name(), err))
				}
			}
			return errors.Join(errs...)
		},
	})
	return cmd
}

// startBackupMonitor arranca la revisión de backups si hay carpeta.
func startBackupMonitor(ctx context.Context, d usecase.Deps, dir string, maxAge time.Duration, ops []ports.OpsNotifier, inspector ports.BackupInspector) func() error {
	if dir == "" {
		return nil
	}
	m := usecase.NewBackupMonitor(d, inspector, ops...)
	if maxAge > 0 {
		m.MaxAge = maxAge
	}
	return func() error { return m.Run(ctx) }
}
