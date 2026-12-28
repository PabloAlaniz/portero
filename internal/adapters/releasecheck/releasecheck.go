// Package releasecheck averigua si hay una versión publicada más nueva que
// la instalada, para avisarlo al final de un comando.
//
// Pregunta a lo sumo una vez por día (el resultado se guarda en un archivo
// junto a la configuración del usuario) y nunca hace fallar ni demora a
// quien lo llama: sin red, simplemente no hay aviso. El pedido no lleva
// ningún dato del usuario ni de sus búsquedas.
package releasecheck

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// DefaultURL es la última release publicada del proyecto.
const DefaultURL = "https://api.github.com/repos/PabloAlaniz/portero/releases/latest"

// Checker consulta la última versión publicada.
type Checker struct {
	URL       string        // DefaultURL si está vacío
	CachePath string        // vacío: sin caché (pregunta siempre)
	TTL       time.Duration // 24 h si es cero
	Timeout   time.Duration // 3 s si es cero
	UserAgent string
	Now       func() time.Time
}

type cached struct {
	Latest    string    `json:"latest"`
	CheckedAt time.Time `json:"checked_at"`
}

// DefaultCachePath es el archivo de caché junto a la configuración del usuario.
func DefaultCachePath() (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "portero", "release-check.json"), nil
}

// Latest devuelve la última versión publicada sin la "v" inicial ("" si no
// se pudo saber). Una consulta fallida también cuenta para el TTL: sin red
// no se reintenta en cada comando.
func (c Checker) Latest(ctx context.Context) string {
	now := time.Now
	if c.Now != nil {
		now = c.Now
	}
	ttl := c.TTL
	if ttl <= 0 {
		ttl = 24 * time.Hour
	}
	var prev cached
	if c.CachePath != "" {
		if b, err := os.ReadFile(c.CachePath); err == nil {
			_ = json.Unmarshal(b, &prev)
		}
		if !prev.CheckedAt.IsZero() && now().Sub(prev.CheckedAt) < ttl {
			return prev.Latest
		}
	}
	latest := c.fetch(ctx)
	if latest == "" {
		latest = prev.Latest
	}
	if c.CachePath != "" {
		if b, err := json.Marshal(cached{Latest: latest, CheckedAt: now().UTC()}); err == nil {
			if os.MkdirAll(filepath.Dir(c.CachePath), 0o700) == nil {
				_ = os.WriteFile(c.CachePath, b, 0o600)
			}
		}
	}
	return latest
}

func (c Checker) fetch(ctx context.Context) string {
	url, timeout := c.URL, c.Timeout
	if url == "" {
		url = DefaultURL
	}
	if timeout <= 0 {
		timeout = 3 * time.Second
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return ""
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	if c.UserAgent != "" {
		req.Header.Set("User-Agent", c.UserAgent)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return ""
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return ""
	}
	var body struct {
		TagName string `json:"tag_name"`
	}
	if json.NewDecoder(http.MaxBytesReader(nil, resp.Body, 1<<20)).Decode(&body) != nil {
		return ""
	}
	v := strings.TrimPrefix(strings.TrimSpace(body.TagName), "v")
	if _, ok := parse(v); !ok {
		return ""
	}
	return v
}

// Newer indica si latest es una versión posterior a current. Con una versión
// que no es X.Y.Z (un build local, "dev") devuelve false: no hay con qué
// comparar.
func Newer(current, latest string) bool {
	a, ok1 := parse(current)
	b, ok2 := parse(latest)
	if !ok1 || !ok2 {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return b[i] > a[i]
		}
	}
	return false
}

// parse lee "X.Y.Z" (con "v" opcional; un sufijo -rc o +meta se ignora).
func parse(v string) ([3]int, bool) {
	var out [3]int
	v = strings.TrimPrefix(strings.TrimSpace(v), "v")
	if i := strings.IndexAny(v, "-+"); i >= 0 {
		v = v[:i]
	}
	parts := strings.Split(v, ".")
	if len(parts) != 3 {
		return out, false
	}
	for i, p := range parts {
		n, err := strconv.Atoi(p)
		if err != nil || n < 0 {
			return out, false
		}
		out[i] = n
	}
	return out, true
}
