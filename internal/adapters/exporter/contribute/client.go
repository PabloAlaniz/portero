package contribute

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/pabloalaniz/portero/internal/domain"
)

// Credentials es la configuración local de quien aporta. Se guarda con
// permisos 0600 en el directorio de configuración del usuario.
type Credentials struct {
	Server string `json:"server"`
	Key    string `json:"key"`
	// Off apaga los aportes (`portero contribute off`): por defecto cada
	// búsqueda aporta. Vale aunque todavía no haya clave.
	Off bool `json:"off,omitempty"`
}

// ConfigEnv permite usar otro archivo de configuración (tests, varios perfiles).
const ConfigEnv = "PORTERO_CONTRIBUTE_CONFIG"

// DefaultConfigPath devuelve dónde se guardan las credenciales.
func DefaultConfigPath() (string, error) {
	if p := os.Getenv(ConfigEnv); p != "" {
		return p, nil
	}
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "portero", "contribute.json"), nil
}

// SpoolDir es la carpeta de aportes pendientes, junto a la configuración.
func SpoolDir(configPath string) string {
	return filepath.Join(filepath.Dir(configPath), "spool")
}

// ErrNotLoggedIn indica que no hay credenciales guardadas.
var ErrNotLoggedIn = errors.New("no hay clave de aportante: corré `portero contribute login --server <url>`")

// LoadCredentials lee las credenciales. Si no existen devuelve ErrNotLoggedIn.
func LoadCredentials(path string) (Credentials, error) {
	var c Credentials
	b, err := os.ReadFile(path) //nolint:gosec // G304: archivo de configuración del propio usuario
	if errors.Is(err, os.ErrNotExist) {
		return c, ErrNotLoggedIn
	}
	if err != nil {
		return c, err
	}
	if err := json.Unmarshal(b, &c); err != nil {
		return c, fmt.Errorf("leyendo %s: %w", path, err)
	}
	if c.Server == "" || c.Key == "" {
		return c, ErrNotLoggedIn
	}
	return c, nil
}

// SaveCredentials guarda las credenciales con permisos 0600.
func SaveCredentials(path string, c Credentials) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	b, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, append(b, '\n'), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// Client habla con la API de aportes del servidor.
type Client struct {
	Server string
	Key    string
	HTTP   *http.Client
	// UserAgent identifica la herramienta (no a quien aporta).
	UserAgent string
}

// NewClient crea un cliente con timeouts razonables.
func NewClient(server, key, userAgent string) (*Client, error) {
	u, err := url.Parse(strings.TrimRight(server, "/"))
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
		return nil, fmt.Errorf("servidor inválido: %q (ej. https://portero.ar)", server)
	}
	return &Client{Server: u.String(), Key: key, HTTP: &http.Client{Timeout: 5 * time.Minute}, UserAgent: userAgent}, nil
}

// APIError es una respuesta de error del servidor.
type APIError struct {
	Status  int
	Message string
}

func (e *APIError) Error() string { return fmt.Sprintf("servidor: HTTP %d: %s", e.Status, e.Message) }

// Retryable indica si conviene reintentar más tarde (el aporte queda pendiente).
func (e *APIError) Retryable() bool {
	return e.Status == http.StatusTooManyRequests || e.Status >= 500 || e.Status == http.StatusUnauthorized
}

func (c *Client) do(ctx context.Context, method, path string, body io.Reader, gz bool, out any) error {
	req, err := http.NewRequestWithContext(ctx, method, c.Server+path, body)
	if err != nil {
		return err
	}
	if c.Key != "" {
		req.Header.Set("Authorization", "Bearer "+c.Key)
	}
	if gz {
		req.Header.Set("Content-Type", "application/x-ndjson")
		req.Header.Set("Content-Encoding", "gzip")
	}
	if c.UserAgent != "" {
		req.Header.Set("User-Agent", c.UserAgent)
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode/100 != 2 {
		var e struct {
			Error string `json:"error"`
		}
		_ = json.Unmarshal(b, &e)
		if e.Error == "" {
			e.Error = strings.TrimSpace(string(b))
		}
		return &APIError{Status: resp.StatusCode, Message: e.Error}
	}
	if out != nil {
		return json.Unmarshal(b, out)
	}
	return nil
}

// Register pide una clave de aportante nueva.
func (c *Client) Register(ctx context.Context) (string, domain.Contributor, error) {
	var out struct {
		Key         string             `json:"key"`
		Contributor domain.Contributor `json:"contributor"`
	}
	err := c.do(ctx, http.MethodPost, "/api/v1/contributors", nil, false, &out)
	return out.Key, out.Contributor, err
}

// Me devuelve el estado de la clave.
func (c *Client) Me(ctx context.Context) (domain.Contributor, error) {
	var out domain.Contributor
	err := c.do(ctx, http.MethodGet, "/api/v1/contributors/me", nil, false, &out)
	return out, err
}

// Upload sube un aporte ya comprimido.
func (c *Client) Upload(ctx context.Context, gz []byte) (domain.ContributionReceipt, error) {
	var out domain.ContributionReceipt
	err := c.do(ctx, http.MethodPost, "/api/v1/contributions", bytes.NewReader(gz), true, &out)
	return out, err
}
