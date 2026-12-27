package main

import (
	"bytes"
	"compress/gzip"
	"errors"
	"fmt"
	"net/url"
	"os"
	"strings"

	"github.com/spf13/cobra"

	"github.com/pabloalaniz/portero/internal/app"
	"github.com/pabloalaniz/portero/internal/ports"
)

// newFetchCmd baja el HTML crudo de una página de una fuente, tal como lo
// recibe su parser: sirve para guardar fixtures nuevos cuando cambia el HTML (ver
// docs/cambio-html.md).
func newFetchCmd(g *globalFlags) *cobra.Command {
	var out string
	cmd := &cobra.Command{
		Use:   "fetch <url|ruta>",
		Short: "Guarda el HTML crudo de una página de una fuente (para fixtures de tests)",
		Example: `  portero fetch /departamentos-alquiler-palermo.html -o testdata/zonaprop/listing_palermo_p1_2026-11-02.html.gz
  portero fetch /propiedades/clasificado/-48845214.html -o ficha.html`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if out == "" {
				return errors.New("falta -o archivo (.gz para comprimir)")
			}
			cat, err := g.catalog()
			if err != nil {
				return err
			}
			target, err := resolveSiteURL(cat, args[0])
			if err != nil {
				return err
			}
			a, err := app.New(g.cfg, nil)
			if err != nil {
				return err
			}
			defer a.Close()
			resp, err := a.Deps.Fetcher.Fetch(cmd.Context(), ports.FetchRequest{URL: target})
			if err != nil {
				return err
			}
			body := resp.Body
			if strings.HasSuffix(out, ".gz") {
				var b bytes.Buffer
				zw, _ := gzip.NewWriterLevel(&b, gzip.BestCompression)
				if _, err := zw.Write(body); err != nil {
					return err
				}
				if err := zw.Close(); err != nil {
					return err
				}
				body = b.Bytes()
			}
			if err := os.WriteFile(out, body, 0o644); err != nil { //nolint:gosec // G306: fixture del usuario
				return err
			}
			a.Logger.Info("página guardada", "url", resp.FinalURL, "status", resp.StatusCode, "kb", len(resp.Body)/1024, "archivo", out)
			return nil
		},
	}
	cmd.Flags().StringVarP(&out, "out", "o", "", "archivo de salida (.gz = comprimido)")
	return cmd
}

// resolveSiteURL completa una ruta ("/departamentos-....html") con la URL
// base de la fuente elegida y acepta solo páginas HTML públicas de una fuente
// registrada: nada de otros hosts ni de APIs internas (política del proyecto).
func resolveSiteURL(cat ports.SourceCatalog, raw string) (string, error) {
	src, ok := cat.ByURL(raw)
	if !ok {
		return "", fmt.Errorf("ninguna fuente reconoce %q (ver `portero fuentes`)", raw)
	}
	if strings.HasPrefix(raw, "/") {
		raw = strings.TrimSuffix(src.Info().BaseURL, "/") + raw
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return "", fmt.Errorf("URL inválida: %q", raw)
	}
	if strings.Contains(u.Path, "-api/") {
		return "", errors.New("las APIs internas de las fuentes no se consultan; usá la página HTML")
	}
	return raw, nil
}
