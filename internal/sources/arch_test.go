// Package sources_test verifica la regla que depguard no puede expresar:
// ninguna fuente importa a otra. Cada fuente es independiente; lo que
// comparten vive en sourcekit (y sourcetest, para los tests).
package sources_test

import (
	"os/exec"
	"strings"
	"testing"
)

const prefix = "github.com/pabloalaniz/portero/internal/sources/"

func TestSourcesDoNotImportEachOther(t *testing.T) {
	out, err := exec.Command("go", "list", "-f", `{{.ImportPath}} {{join .Imports " "}}`, "./...").Output()
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		fields := strings.Fields(line)
		if len(fields) == 0 {
			continue
		}
		from := source(fields[0])
		if from == "" {
			continue
		}
		for _, imp := range fields[1:] {
			if to := source(imp); to != "" && to != from {
				t.Errorf("la fuente %s importa a la fuente %s (%s): lo común va en sourcekit", from, to, imp)
			}
		}
	}
}

// source devuelve la fuente de un paquete ("zonaprop" para .../sources/zonaprop/internal/urls),
// o "" si es compartido (sourcekit, sourcetest) o no es de sources.
func source(pkg string) string {
	rest, ok := strings.CutPrefix(pkg, prefix)
	if !ok {
		return ""
	}
	name, _, _ := strings.Cut(rest, "/")
	if name == "sourcekit" || name == "sourcetest" {
		return ""
	}
	return name
}
