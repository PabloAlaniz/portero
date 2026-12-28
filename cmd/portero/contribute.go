package main

import (
	"errors"
	"fmt"
	"os"

	"github.com/spf13/cobra"

	"github.com/pabloalaniz/portero/internal/adapters/exporter/contribute"
	"github.com/pabloalaniz/portero/internal/app"
	"github.com/pabloalaniz/portero/internal/config"
)

const contributeLong = `Por defecto, las búsquedas que corras se suben también a una web
compartida, donde cada aviso suma historia: precio en el tiempo, días
publicado, vistas, bajas. La primera vez se pide sola una clave anónima.

Es opcional: --share=false deja afuera una corrida y "portero contribute
off" las deja afuera a todas (contribute on vuelve a aportar).

Qué se envía: los avisos que encontraste, la búsqueda que hiciste (operación,
tipo, zona, filtros), si la recorriste entera, la versión de la herramienta y
una muestra del HTML de las páginas para verificar los datos.
Qué NO se envía: tu nombre, email, cookies ni nada de tu computadora. La
clave es anónima y el servidor no guarda tu IP (la usa solo para limitar
pedidos).

La herramienta nunca recibe pedidos del servidor: solo sube lo que vos
elegiste buscar, al mismo ritmo de siempre.`

func newContributeCmd(g *globalFlags) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "contribute",
		Short: "Aportar tus búsquedas a una web compartida (opcional)",
		Long:  contributeLong,
	}
	cmd.AddCommand(newContributeLoginCmd(g), newContributeStatusCmd(g), newContributeFlushCmd(g),
		newContributeSwitchCmd(g, true), newContributeSwitchCmd(g, false), newContributeLogoutCmd(g))
	return cmd
}

func newContributeLoginCmd(g *globalFlags) *cobra.Command {
	var server string
	cmd := &cobra.Command{
		Use:   "login",
		Short: "Crea (o muestra) tu clave de aportante anónima",
		Long: `Pide una clave anónima a la web compartida y la guarda. No hace falta:
la primera búsqueda que aporta la crea sola. Sirve para elegir otro
servidor (--server).`,
		Example: `  portero contribute login
  portero contribute login --server http://127.0.0.1:8081`,
		RunE: func(cmd *cobra.Command, _ []string) error {
			path, err := app.ContributeConfigPath(g.cfg)
			if err != nil {
				return err
			}
			c, err := app.EnsureContributor(cmd.Context(), g.cfg, server, version)
			if err != nil {
				return err
			}
			out := cmd.OutOrStdout()
			fmt.Fprintf(out, "clave de aportante para %s guardada en %s\n", c.Server, path)
			if c.Off {
				fmt.Fprintln(out, "los aportes están apagados (portero contribute on para volver a aportar)")
			} else {
				fmt.Fprintln(out, "tus búsquedas se aportan (portero contribute off para dejar de hacerlo)")
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&server, "server", "", "web compartida (default: "+config.DefaultContributeServer+" o $PORTERO_CONTRIBUTE_SERVER)")
	return cmd
}

func newContributeStatusCmd(g *globalFlags) *cobra.Command {
	return &cobra.Command{
		Use:   "status",
		Short: "Muestra la clave, los aportes recibidos por el servidor y los pendientes",
		RunE: func(cmd *cobra.Command, _ []string) error {
			cl, up, creds, err := app.ContributeClient(g.cfg, nil, version)
			if err != nil {
				return err
			}
			out := cmd.OutOrStdout()
			pending, _ := up.Pending()
			fmt.Fprintf(out, "servidor:   %s\naporta:     %v\npendientes: %d\n", creds.Server, !creds.Off, len(pending))
			me, err := cl.Me(cmd.Context())
			if err != nil {
				fmt.Fprintf(out, "servidor no disponible: %v\n", err)
				return nil
			}
			fmt.Fprintf(out, "aportante:  #%d (desde %s)\naportes:    %d (%d aceptados)\n",
				me.ID, me.CreatedAt.Format("2006-01-02"), me.Contributions, me.Accepted)
			return nil
		},
	}
}

func newContributeFlushCmd(g *globalFlags) *cobra.Command {
	return &cobra.Command{
		Use:   "flush",
		Short: "Sube los aportes que quedaron pendientes (servidor caído, sin red)",
		RunE: func(cmd *cobra.Command, _ []string) error {
			logger := app.NewLogger(os.Stderr, g.cfg.LogLevel, g.cfg.LogFormat)
			_, up, _, err := app.ContributeClient(g.cfg, logger, version)
			if err != nil {
				return err
			}
			res := up.Flush(cmd.Context())
			fmt.Fprintf(cmd.OutOrStdout(), "subidos: %d (aceptados %d, en revisión %d) · rechazados: %d · pendientes: %d\n",
				res.Uploaded, res.Accepted, res.Quarantined, res.Rejected, res.Pending)
			return nil
		},
	}
}

// newContributeSwitchCmd arma `contribute on` y `contribute off`. No hace
// falta tener clave: "off" se guarda igual, así nunca se llega a pedir una.
func newContributeSwitchCmd(g *globalFlags, on bool) *cobra.Command {
	use, short, msg := "off", "Deja de aportar tus búsquedas (hasta contribute on)", "aportes apagados: tus búsquedas quedan solo en tu computadora"
	if on {
		use, short, msg = "on", "Vuelve a aportar tus búsquedas (el valor por defecto)", "aportes prendidos: tus búsquedas se suman a la web compartida"
	}
	return &cobra.Command{
		Use:   use,
		Short: short,
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			path, err := app.ContributeConfigPath(g.cfg)
			if err != nil {
				return err
			}
			c, err := contribute.LoadCredentials(path)
			if err != nil && !errors.Is(err, contribute.ErrNotLoggedIn) {
				return err
			}
			c.Off = !on
			if err := contribute.SaveCredentials(path, c); err != nil {
				return err
			}
			fmt.Fprintln(cmd.OutOrStdout(), msg)
			return nil
		},
	}
}

func newContributeLogoutCmd(g *globalFlags) *cobra.Command {
	return &cobra.Command{
		Use:   "logout",
		Short: "Borra la clave guardada (los aportes ya subidos quedan en el servidor)",
		RunE: func(cmd *cobra.Command, _ []string) error {
			path, err := app.ContributeConfigPath(g.cfg)
			if err != nil {
				return err
			}
			// Sin clave y con "off": si se borrara el archivo, la próxima
			// búsqueda pediría una clave nueva y volvería a aportar.
			if err := contribute.SaveCredentials(path, contribute.Credentials{Off: true}); err != nil {
				return err
			}
			fmt.Fprintln(cmd.OutOrStdout(), "clave borrada; tus búsquedas ya no se aportan (portero contribute on para volver)")
			return nil
		},
	}
}
