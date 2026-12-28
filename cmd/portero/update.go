package main

import (
	"context"
	"fmt"
	"io"
	"os"

	"github.com/pabloalaniz/portero/internal/adapters/releasecheck"
)

// noUpdateCheckEnv apaga el aviso de versión nueva.
const noUpdateCheckEnv = "PORTERO_NO_UPDATE_CHECK"

// updateNoticeCommands son los comandos que avisan al terminar: los que usa
// una persona en su computadora. serve, watch y el resto no preguntan nada.
var updateNoticeCommands = map[string]bool{"search": true, "crawl": true, "detail": true, "doctor": true}

// updateNotice escribe una línea si hay una versión publicada más nueva que
// la instalada. Un build local ("dev") no avisa.
func updateNotice(ctx context.Context, w io.Writer, command, current string, check func(context.Context) string) {
	if !updateNoticeCommands[command] || os.Getenv(noUpdateCheckEnv) != "" {
		return
	}
	if !releasecheck.Newer(current, "9999.0.0") { // la instalada no es X.Y.Z
		return
	}
	if latest := check(ctx); releasecheck.Newer(current, latest) {
		fmt.Fprintf(w, "aviso: hay una versión nueva de portero (%s; tenés la %s): https://github.com/PabloAlaniz/portero/releases/latest\n", latest, current)
	}
}

// latestRelease consulta la última versión publicada, a lo sumo una vez por día.
func latestRelease(ctx context.Context) string {
	path, err := releasecheck.DefaultCachePath()
	if err != nil {
		path = ""
	}
	return releasecheck.Checker{CachePath: path, UserAgent: "portero/" + version}.Latest(ctx)
}
