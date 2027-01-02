// Package config define la configuración de la aplicación con valores por
// defecto razonables (ritmo bajo para evitar bloqueos). Los flags de la CLI y las
// variables de entorno PORTERO_* pisan estos valores.
package config

import (
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/pabloalaniz/portero/internal/domain"
)

// FetcherConfig configura el método de descarga.
type FetcherConfig struct {
	// Name selecciona el adaptador: http | tls-client | browser | plain.
	// Vacío = el que necesita cada fuente (ports.SourcePolicy.Fetcher).
	Name    string
	Timeout time.Duration
	Proxy   string
	// Profile de impersonación TLS para "http": chrome | firefox | safari.
	Profile string
	// Opciones del navegador headless.
	BrowserPath   string
	Headless      bool
	UserDataDir   string
	ChallengeWait time.Duration
	// Proxies: lista para rotar (se suma a Proxy). Con más de uno, se usa uno
	// por vez y se rota ante challenge/429/403.
	Proxies       []string
	ProxyFile     string
	ProxyCooldown time.Duration
	// RotateOnNetworkError rota también si el proxy no responde.
	RotateOnNetworkError bool
	// ProxyBypass (solo browser): --proxy-bypass-list, útil en tests locales.
	ProxyBypass string
	// BrowserTabs es el tamaño del pool de pestañas del fetcher browser.
	BrowserTabs int
	// BrowserNoSandbox desactiva el sandbox de Chrome (solo en contenedores).
	BrowserNoSandbox bool
}

// Config es la configuración completa.
type Config struct {
	// Source es la fuente de los comandos (vacío = la fuente por defecto).
	Source domain.SourceID
	// BaseURL pisa la URL base de la fuente elegida (--base-url; sirve para
	// probar contra un sitio local). Vacío = la de la fuente.
	BaseURL string
	// SourceBaseURLs pisa la URL base de cada fuente
	// (PORTERO_SOURCE_<ID>_BASE_URL, p. ej. PORTERO_SOURCE_ZONAPROP_BASE_URL).
	SourceBaseURLs map[domain.SourceID]string
	Fetcher        FetcherConfig
	// Espera aleatoria entre requests (rate limit con jitter).
	DelayMin, DelayMax time.Duration
	// Reintentos ante 429/5xx/challenge/errores de red.
	MaxAttempts    int
	RetryBaseDelay time.Duration
	RetryMaxDelay  time.Duration
	ChallengeDelay time.Duration
	// Salida.
	Format string // jsonl | json | csv
	Out    string // "-" = stdout
	// Directorio de checkpoints para --resume.
	CheckpointDir string
	LogLevel      string // debug | info | warn | error
	LogFormat     string // text | json
	// Share sube a la web compartida los avisos de esta corrida. La CLI lo
	// prende por defecto (--share=false o PORTERO_SHARE=0 lo apagan para una
	// corrida; `portero contribute off`, para siempre).
	Share bool
	// ShareForced: se pidió aportar a mano (--share, casilla de la web
	// local), así que se aporta aunque las credenciales digan "off".
	ShareForced bool
	// ContributeConfig es el archivo de credenciales de aportante (vacío =
	// el de siempre en el directorio de configuración del usuario).
	ContributeConfig string
	// ShareDisabled apaga los aportes pase lo que pase (el servidor no se
	// aporta a sí mismo).
	ShareDisabled bool
	// ContributeServer es la web compartida a la que se aporta. La primera
	// vez que se aporta se pide ahí una clave anónima, sin pasos manuales.
	ContributeServer string
}

// DefaultContributeServer es la web compartida del proyecto. Se puede
// cambiar con PORTERO_CONTRIBUTE_SERVER (p. ej. para probar en local).
const DefaultContributeServer = "https://portero.ar"

// Default devuelve la configuración por defecto.
func Default() Config {
	return Config{
		Fetcher: FetcherConfig{
			Timeout:              30 * time.Second,
			Profile:              "chrome",
			Headless:             true,
			ChallengeWait:        20 * time.Second,
			BrowserTabs:          1,
			ProxyCooldown:        10 * time.Minute,
			RotateOnNetworkError: true,
		},
		DelayMin:         4 * time.Second,
		DelayMax:         9 * time.Second,
		MaxAttempts:      3,
		RetryBaseDelay:   3 * time.Second,
		RetryMaxDelay:    2 * time.Minute,
		ChallengeDelay:   20 * time.Second,
		Format:           "jsonl",
		Out:              "-",
		CheckpointDir:    ".portero/checkpoints",
		ContributeServer: DefaultContributeServer,
		LogLevel:         "info",
		LogFormat:        "text",
	}
}

// FromEnv aplica variables de entorno PORTERO_* sobre c.
func (c Config) FromEnv() Config {
	str := func(k string, dst *string) {
		if v, ok := os.LookupEnv(k); ok && v != "" {
			*dst = v
		}
	}
	dur := func(k string, dst *time.Duration) {
		if v, ok := os.LookupEnv(k); ok {
			if d, err := time.ParseDuration(v); err == nil {
				*dst = d
			}
		}
	}
	if v := os.Getenv("PORTERO_SOURCE"); v != "" {
		c.Source = domain.SourceID(strings.ToLower(v))
	}
	c.SourceBaseURLs = sourceBaseURLs(os.Environ(), c.SourceBaseURLs)
	str("PORTERO_FETCHER", &c.Fetcher.Name)
	str("PORTERO_PROXY", &c.Fetcher.Proxy)
	str("PORTERO_PROXY_FILE", &c.Fetcher.ProxyFile)
	if v := os.Getenv("PORTERO_PROXIES"); v != "" {
		c.Fetcher.Proxies = append(c.Fetcher.Proxies, strings.FieldsFunc(v, func(r rune) bool { return r == ',' || r == ' ' })...)
	}
	str("PORTERO_BROWSER_PATH", &c.Fetcher.BrowserPath)
	str("PORTERO_USER_DATA_DIR", &c.Fetcher.UserDataDir)
	str("PORTERO_FORMAT", &c.Format)
	str("PORTERO_CHECKPOINT_DIR", &c.CheckpointDir)
	str("PORTERO_LOG_LEVEL", &c.LogLevel)
	dur("PORTERO_DELAY_MIN", &c.DelayMin)
	dur("PORTERO_DELAY_MAX", &c.DelayMax)
	if v, ok := os.LookupEnv("PORTERO_BROWSER_NO_SANDBOX"); ok {
		if b, err := strconv.ParseBool(v); err == nil {
			c.Fetcher.BrowserNoSandbox = b
		}
	}
	if v, ok := os.LookupEnv("PORTERO_SHARE"); ok {
		if b, err := strconv.ParseBool(v); err == nil {
			c.Share = b
		}
	}
	str("PORTERO_CONTRIBUTE_CONFIG", &c.ContributeConfig)
	str("PORTERO_CONTRIBUTE_SERVER", &c.ContributeServer)
	if v, ok := os.LookupEnv("PORTERO_HEADLESS"); ok {
		if b, err := strconv.ParseBool(v); err == nil {
			c.Fetcher.Headless = b
		}
	}
	return c
}

// sourceBaseURLs lee PORTERO_SOURCE_<ID>_BASE_URL de env (formato KEY=valor).
func sourceBaseURLs(env []string, base map[domain.SourceID]string) map[domain.SourceID]string {
	const pre, suf = "PORTERO_SOURCE_", "_BASE_URL"
	out := map[domain.SourceID]string{}
	for k, v := range base {
		out[k] = v
	}
	for _, kv := range env {
		k, v, _ := strings.Cut(kv, "=")
		if v == "" || !strings.HasPrefix(k, pre) || !strings.HasSuffix(k, suf) || len(k) <= len(pre)+len(suf) {
			continue
		}
		out[domain.SourceID(strings.ToLower(k[len(pre):len(k)-len(suf)]))] = v
	}
	if len(out) == 0 {
		return nil
	}
	return out
}
