package main

import (
	"fmt"
	"strings"
	"text/tabwriter"

	"github.com/spf13/cobra"

	"github.com/pabloalaniz/portero/internal/ports"
)

// newSourcesCmd lista las fuentes registradas y qué sabe hacer cada una.
func newSourcesCmd(g *globalFlags) *cobra.Command {
	return &cobra.Command{
		Use:     "fuentes",
		Aliases: []string{"sources"},
		Short:   "Lista las fuentes de avisos disponibles (ver docs/fuentes.md para sumar una)",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			cat, err := g.catalog()
			if err != nil {
				return err
			}
			def := cat.Default().Info().ID
			tw := tabwriter.NewWriter(cmd.OutOrStdout(), 0, 0, 2, ' ', 0)
			fmt.Fprintln(tw, "ID\tNOMBRE\tURL BASE\tPÁGINAS POR BÚSQUEDA\tCAPACIDADES")
			for _, s := range cat.All() {
				i := s.Info()
				id := string(i.ID)
				if i.ID == def {
					id += " *"
				}
				fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\n", id, i.Name, i.BaseURL, pagesCap(s.Policy()), capabilities(s))
			}
			if err := tw.Flush(); err != nil {
				return err
			}
			fmt.Fprintln(cmd.OutOrStdout(), "\n* la fuente por defecto (--source o PORTERO_SOURCE para elegir otra)")
			return nil
		},
	}
}

// pagesCap es el tope de páginas por búsqueda de la fuente.
func pagesCap(p ports.SourcePolicy) string {
	if p.MaxPagesPerSearch <= 0 {
		return "sin tope"
	}
	return fmt.Sprintf("hasta %d", p.MaxPagesPerSearch)
}

func capabilities(s ports.Source) string {
	c := []string{"búsqueda", "ficha"}
	if _, ok := s.(ports.SearchURLParser); ok {
		c = append(c, "--url")
	}
	if _, ok := s.(ports.SitemapSource); ok {
		c = append(c, "sitemap")
	}
	if s.Policy().PriceSplit {
		c = append(c, "partición por precio")
	}
	return strings.Join(c, ", ")
}
