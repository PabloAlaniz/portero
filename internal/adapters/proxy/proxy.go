// Package proxy valida URLs de proxy y administra un pool con rotación y
// enfriamiento (cooldown) para los proxies que fueron bloqueados.
package proxy

import (
	"bufio"
	"errors"
	"fmt"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"
)

// Parse valida una URL de proxy: http://, https://, socks5:// o socks5h://,
// con usuario:clave opcional.
func Parse(raw string) (*url.URL, error) {
	raw = strings.TrimSpace(raw)
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || u.Port() == "" {
		return nil, fmt.Errorf("proxy inválido %q (formato: esquema://[usuario:clave@]host:puerto)", raw)
	}
	switch u.Scheme {
	case "http", "https", "socks5", "socks5h":
		return u, nil
	}
	return nil, fmt.Errorf("esquema de proxy %q no soportado (http, https, socks5, socks5h)", u.Scheme)
}

// Redact oculta la clave para loguear.
func Redact(raw string) string {
	u, err := url.Parse(strings.TrimSpace(raw)) // igual que Parse
	if err != nil {
		return "proxy-invalido"
	}
	return u.Redacted()
}

// ParseList acepta una lista separada por comas, espacios o saltos de línea.
// Ignora líneas vacías y comentarios (#).
func ParseList(s string) ([]string, error) {
	var out []string
	for _, line := range strings.Split(s, "\n") {
		if i := strings.IndexByte(line, '#'); i >= 0 {
			line = line[:i]
		}
		for _, f := range strings.FieldsFunc(line, func(r rune) bool { return r == ',' || r == ' ' || r == '\t' || r == '\r' }) {
			if _, err := Parse(f); err != nil {
				return nil, err
			}
			out = append(out, f)
		}
	}
	return out, nil
}

// LoadFile lee una lista de proxies de un archivo (uno por línea).
func LoadFile(path string) ([]string, error) {
	f, err := os.Open(path) //nolint:gosec // G304: --proxy-file lo indica el usuario
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var b strings.Builder
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		b.WriteString(sc.Text())
		b.WriteByte('\n')
	}
	if err := sc.Err(); err != nil {
		return nil, err
	}
	return ParseList(b.String())
}

// Pool rota proxies en orden. Current es "pegajoso": se usa el mismo proxy
// (y su sesión/cookies) hasta que falla; recién ahí se pasa al siguiente.
type Pool struct {
	mu       sync.Mutex
	proxies  []string
	until    []time.Time // enfriamiento por proxy
	cur      int
	Cooldown time.Duration
	Now      func() time.Time
}

// NewPool crea el pool. cooldown <= 0 usa 10 minutos.
func NewPool(proxies []string, cooldown time.Duration) (*Pool, error) {
	if len(proxies) == 0 {
		return nil, errors.New("lista de proxies vacía")
	}
	for _, p := range proxies {
		if _, err := Parse(p); err != nil {
			return nil, err
		}
	}
	if cooldown <= 0 {
		cooldown = 10 * time.Minute
	}
	return &Pool{
		proxies: append([]string(nil), proxies...), until: make([]time.Time, len(proxies)),
		Cooldown: cooldown, Now: time.Now,
	}, nil
}

// Len devuelve la cantidad de proxies.
func (p *Pool) Len() int { return len(p.proxies) }

// Current devuelve el proxy en uso.
func (p *Pool) Current() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.proxies[p.cur]
}

// Fail marca el proxy como bloqueado (si sigue siendo el actual) y pasa al
// próximo disponible. Si todos están enfriándose, elige el que se libera antes.
// Devuelve el nuevo proxy actual.
func (p *Pool) Fail(proxy string) string {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.proxies[p.cur] != proxy {
		return p.proxies[p.cur] // otro pedido ya rotó
	}
	now := p.Now()
	p.until[p.cur] = now.Add(p.Cooldown)
	best := -1
	for i := 1; i <= len(p.proxies); i++ {
		j := (p.cur + i) % len(p.proxies)
		if !p.until[j].After(now) {
			best = j
			break
		}
		if best == -1 || p.until[j].Before(p.until[best]) {
			best = j
		}
	}
	p.cur = best
	return p.proxies[p.cur]
}
