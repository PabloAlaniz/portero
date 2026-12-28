package main

import (
	"fmt"

	"github.com/spf13/cobra"

	"github.com/pabloalaniz/portero/internal/adapters/store/pgstore"
	"github.com/pabloalaniz/portero/internal/app"
)

func newMigrateCmd() *cobra.Command {
	var dbURL string
	var status bool
	cmd := &cobra.Command{
		Use:   "migrate",
		Short: "Aplica las migraciones pendientes de la base Postgres",
		Long: `Crea o actualiza el esquema de la base Postgres que usan serve y --format postgres.
Es seguro correrlo varias veces y desde varios procesos a la vez (usa un lock).
serve también migra al arrancar; este comando sirve para hacerlo antes de un deploy.`,
		Example: `  PORTERO_DATABASE_URL=postgres://localhost:5432/portero portero migrate
  portero migrate --db postgres://localhost:5432/portero --status`,
		RunE: func(cmd *cobra.Command, _ []string) error {
			ctx := cmd.Context()
			d, err := pgstore.ConnectNoMigrate(ctx, app.DatabaseURL(dbURL))
			if err != nil {
				return err
			}
			defer d.Close()
			out := cmd.OutOrStdout()
			if status {
				v, err := d.SchemaVersion(ctx)
				if err != nil {
					v = 0 // base vacía: todavía no hay schema_migrations
				}
				fmt.Fprintf(out, "esquema: %d de %d migraciones\n", v, pgstore.KnownMigrations())
				return nil
			}
			n, err := d.Migrate(ctx)
			if err != nil {
				return err
			}
			v, _ := d.SchemaVersion(ctx)
			fmt.Fprintf(out, "migraciones aplicadas: %d (esquema en la versión %d)\n", n, v)
			return nil
		},
	}
	cmd.Flags().StringVar(&dbURL, "db", "", "URL de Postgres (default: "+app.DatabaseURLEnv+")")
	cmd.Flags().BoolVar(&status, "status", false, "mostrar la versión del esquema sin migrar")
	return cmd
}
