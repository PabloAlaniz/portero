package proxy

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestParse(t *testing.T) {
	for _, ok := range []string{"http://1.2.3.4:8080", "https://u:p@proxy.example:443", "socks5://127.0.0.1:1080", "socks5h://u:p@h:1"} {
		if _, err := Parse(ok); err != nil {
			t.Errorf("%s: %v", ok, err)
		}
	}
	for _, bad := range []string{"", "1.2.3.4:8080", "ftp://h:21", "http://sinpuerto", "socks4://h:1"} {
		if _, err := Parse(bad); err == nil {
			t.Errorf("%q debería fallar", bad)
		}
	}
	if Redact("http://u:secreto@h:1") != "http://u:xxxxx@h:1" {
		t.Error(Redact("http://u:secreto@h:1"))
	}
}

func TestParseListAndFile(t *testing.T) {
	l, err := ParseList("http://a:1, socks5://b:2\n# comentario\n\nhttp://c:3 # otro")
	if err != nil || len(l) != 3 || l[2] != "http://c:3" {
		t.Fatalf("%v %v", l, err)
	}
	if _, err := ParseList("http://a:1,nada"); err == nil {
		t.Error("lista con basura debería fallar")
	}
	p := filepath.Join(t.TempDir(), "proxies.txt")
	os.WriteFile(p, []byte("http://a:1\nsocks5://u:p@b:2\n"), 0o600)
	if l, err := LoadFile(p); err != nil || len(l) != 2 {
		t.Errorf("%v %v", l, err)
	}
	if _, err := LoadFile(p + ".no"); err == nil {
		t.Error("archivo inexistente")
	}
}

func TestPoolRotationAndCooldown(t *testing.T) {
	now := time.Unix(0, 0)
	p, err := NewPool([]string{"http://a:1", "http://b:2", "http://c:3"}, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	p.Now = func() time.Time { return now }
	if p.Current() != "http://a:1" {
		t.Fatal("arranca por el primero")
	}
	if p.Fail("http://a:1") != "http://b:2" {
		t.Error("rota al segundo")
	}
	if p.Fail("http://a:1") != "http://b:2" {
		t.Error("un fallo viejo de a no debe rotar otra vez")
	}
	if p.Fail("http://b:2") != "http://c:3" {
		t.Error("rota al tercero")
	}
	// todos bloqueados: elige el que se libera antes (a)
	now = now.Add(10 * time.Second)
	if got := p.Fail("http://c:3"); got != "http://a:1" {
		t.Errorf("todos en cooldown: %s", got)
	}
	// pasado el cooldown, b vuelve a estar disponible
	now = now.Add(2 * time.Minute)
	if got := p.Fail("http://a:1"); got != "http://b:2" {
		t.Errorf("después del cooldown: %s", got)
	}
	if _, err := NewPool(nil, 0); err == nil {
		t.Error("pool vacío")
	}
	if _, err := NewPool([]string{"basura"}, 0); err == nil {
		t.Error("proxy inválido")
	}
}
