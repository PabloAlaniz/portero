package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/pabloalaniz/portero/internal/config"
)

func TestProxyListMergesSources(t *testing.T) {
	file := filepath.Join(t.TempDir(), "p.txt")
	os.WriteFile(file, []byte("# lista\nsocks5://c:3\nhttp://a:1\n"), 0o600)
	l, err := ProxyList(config.FetcherConfig{Proxy: "http://a:1", Proxies: []string{"http://b:2,socks5://c:3"}, ProxyFile: file})
	if err != nil || strings.Join(l, " ") != "http://a:1 http://b:2 socks5://c:3" {
		t.Fatalf("%v %v", l, err)
	}
	if _, err := ProxyList(config.FetcherConfig{Proxies: []string{"nada"}}); err == nil {
		t.Error("proxy inválido")
	}
	if _, err := ProxyList(config.FetcherConfig{ProxyFile: file + ".x"}); err == nil {
		t.Error("archivo inexistente")
	}
}

func TestNewFetcherWrapsRotationOnlyWithSeveralProxies(t *testing.T) {
	cfg := config.Default().Fetcher
	cfg.Name = "plain"
	for _, c := range []struct {
		proxies []string
		want    string
	}{
		{nil, "plain"},
		{[]string{"http://127.0.0.1:1"}, "plain"},
		{[]string{"http://127.0.0.1:1", "socks5://127.0.0.1:2"}, "plain+proxies(2)"},
	} {
		cfg.Proxies = c.proxies
		f, err := NewFetcher(cfg)
		if err != nil {
			t.Fatal(err)
		}
		if f.Name() != c.want {
			t.Errorf("%v: %s", c.proxies, f.Name())
		}
		f.Close()
	}
	cfg.Name = "nope"
	if _, err := NewFetcher(cfg); err == nil {
		t.Error("fetcher desconocido con proxies")
	}
}
