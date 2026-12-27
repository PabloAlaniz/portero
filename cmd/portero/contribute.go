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

const contributeLong = `Aportar es opcional. Las búsquedas que corras con --share (o todas, con
contribute always on) se suben también a una web compartida, donde cada
aviso suma historia: precio en el tiempo, días publicado, vistas, bajas. La
primera vez se pide sola una clave anónima.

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
		newContributeAlwaysCmd(g), newContributeLogoutCmd(g))
	return cmd
}

func newContributeLoginCmd(g *globalFlags) *cobra.Command {
	var server string
	var always bool
	cmd := &cobra.Command{
		Use:   "login",
		Short: "Crea (o muestra) tu clave de aportante anónima",
		Long: `Pide una clave anónima a la web compartida y la guarda. No hace falta:
la primera búsqueda con --share la crea sola. Sirve para elegir otro
servidor (--server) o para aportar siempre (--always).`,
		Example: `  portero contribute login --always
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
			if always && !c.Always {
				c.Always = true
				if err := contribute.SaveCredentials(path, c); err != nil {
					return err
				}
			}
			out := cmd.OutOrStdout()
			fmt.Fprintf(out, "clave de aportante para %s guardada en %s\n", c.Server, path)
			if c.Always {
				fmt.Fprintln(out, "todas tus búsquedas se aportan (portero contribute always off para dejar de hacerlo)")
			} else {
				fmt.Fprintln(out, "agregá --share a search, crawl, detail o watch para aportar esa corrida")
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&server, "server", "", "web compartida (default: "+config.DefaultContributeServer+" o $PORTERO_CONTRIBUTE_SERVER)")
	cmd.Flags().BoolVar(&always, "always", false, "aportar todas las búsquedas sin pasar --share")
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
			fmt.Fprintf(out, "servidor:   %s\nsiempre:    %v\npendientes: %d\n", creds.Server, creds.Always, len(pending))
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

func newContributeAlwaysCmd(g *globalFlags) *cobra.Command {
	return &cobra.Command{
		Use:       "always on|off",
		Short:     "Aportar (o no) todas las búsquedas sin pasar --share",
		Args:      cobra.ExactArgs(1),
		ValidArgs: []string{"on", "off"},
		RunE: func(cmd *cobra.Command, args []string) error {
			if args[0] != "on" && args[0] != "off" {
				return fmt.Errorf("usá on u off, no %q", args[0])
			}
			path, err := app.ContributeConfigPath(g.cfg)
			if err != nil {
				return err
			}
			c, err := contribute.LoadCredentials(path)
			if err != nil {
				return err
			}
			c.Always = args[0] == "on"
			if err := contribute.SaveCredentials(path, c); err != nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "aportar siempre: %v\n", c.Always)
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
			if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
				return err
			}
			fmt.Fprintln(cmd.OutOrStdout(), "clave borrada; tus búsquedas ya no se aportan")
			return nil
		},
	}
}
