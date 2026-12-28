package main

import (
	"encoding/json"
	"fmt"
	"io"

	"github.com/spf13/cobra"

	"github.com/pabloalaniz/portero/internal/app"
	"github.com/pabloalaniz/portero/internal/usecase"
)

func newDoctorCmd(g *globalFlags) *cobra.Command {
	var q queryFlags
	var noDetail, asJSON bool
	cmd := &cobra.Command{
		Use:   "doctor",
		Short: "Verifica que los parsers sigan funcionando contra la fuente real (1-2 requests)",
		Long: `Descarga una página de resultados (y la ficha del primer aviso) y verifica que
el parser principal siga extrayendo id, precio, ubicación, fotos y paginación.

Códigos de salida: 0 todo bien, 4 cambió la estructura de la fuente, 3 bloqueado
por el anti-bot (no se pudo verificar), 1 otro error.`,
		Example: `  portero doctor
  portero doctor --location belgrano --operation venta --json`,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if q.location == "" && q.url == "" {
				q.location = "palermo"
			}
			cat, err := g.catalog()
			if err != nil {
				return err
			}
			sq, err := q.build(cat)
			if err != nil {
				return err
			}
			a, err := app.New(g.cfg, nil)
			if err != nil {
				return err
			}
			defer a.Close()
			cr := g.startRun("doctor", a)
			rep, runErr := usecase.NewDoctor(a.Deps).Execute(cmd.Context(), usecase.DoctorInput{Query: sq, Detail: !noDetail})
			if asJSON {
				enc := json.NewEncoder(cmd.OutOrStdout())
				enc.SetIndent("", "  ")
				if err := enc.Encode(rep); err != nil {
					return err
				}
			} else {
				printDoctor(cmd.OutOrStdout(), rep, runErr)
			}
			return cr.finish(rep, runErr)
		},
	}
	q.bind(cmd)
	cmd.Flags().BoolVar(&noDetail, "no-detail", false, "no verificar la ficha (un request menos)")
	cmd.Flags().BoolVar(&asJSON, "json", false, "imprimir el reporte en JSON")
	return cmd
}

func printDoctor(w io.Writer, rep usecase.DoctorReport, err error) {
	fmt.Fprintln(w, "URL:", rep.URL)
	for _, c := range rep.Checks {
		mark := "ok"
		if !c.OK {
			mark = "FALLA"
		}
		fmt.Fprintf(w, "  %-5s %-22s %s\n", mark, c.Name, c.Detail)
	}
	switch {
	case err == nil:
		fmt.Fprintln(w, "estado: OK")
	case exitCode(err) == exitDrift:
		fmt.Fprintln(w, "estado: CAMBIÓ LA ESTRUCTURA DE LA FUENTE")
	default:
		fmt.Fprintln(w, "estado: NO SE PUDO VERIFICAR")
	}
}
