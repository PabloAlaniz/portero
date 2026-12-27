package browser

import (
	"context"
	"os/exec"
	"regexp"
	"time"

	"github.com/chromedp/chromedp"

	"github.com/pabloalaniz/portero/internal/adapters/fetcher"
)

// headlessFlag usa el modo headless "new" (mismo motor que el navegador con
// ventana); el modo viejo es trivial de detectar.
func headlessFlag(on bool) chromedp.ExecAllocatorOption {
	if on {
		return chromedp.Flag("headless", "new")
	}
	return chromedp.Flag("headless", false)
}

var versionRe = regexp.MustCompile(`(\d+)\.\d+\.\d+\.\d+`)

// userAgentFor arma un UA de Chrome de escritorio con la versión mayor del
// binario instalado, para que coincida con la huella real del navegador.
func userAgentFor(execPath string) string {
	candidates := []string{execPath}
	if execPath == "" {
		candidates = []string{"google-chrome", "google-chrome-stable", "chromium", "chromium-browser"}
	}
	for _, c := range candidates {
		if c == "" {
			continue
		}
		out, err := chromeVersion(c)
		if err != nil {
			continue
		}
		if m := versionRe.FindStringSubmatch(string(out)); m != nil {
			return "Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/" + m[1] + ".0.0.0 Safari/537.36"
		}
	}
	return fetcher.ChromeUserAgent
}

// chromeVersion corre `<bin> --version` con un tope de tiempo, para que un
// binario colgado no frene el arranque.
func chromeVersion(bin string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return exec.CommandContext(ctx, bin, "--version").Output() //nolint:gosec // G204: binario de Chrome elegido por el usuario o de una lista fija
}
