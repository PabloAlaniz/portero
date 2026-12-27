package proxy

import (
	"net/url"
	"testing"
)

// FuzzParse: Parse nunca entra en pánico y Redact nunca filtra la clave de un
// proxy válido a los logs.
func FuzzParse(f *testing.F) {
	for _, s := range []string{
		"http://1.2.3.4:8080", "socks5://user:secreta@host:1080", "https://u:p@h:1", "host:80",
		"http://[::1]:3128", "socks5h://a:b@c:d", " http://x:1 ", "ftp://h:21",
	} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, raw string) {
		u, err := Parse(raw)
		if err != nil {
			return
		}
		pw, ok := u.User.Password()
		if !ok || pw == "" || pw == "xxxxx" {
			return
		}
		if Redact(raw) == "proxy-invalido" {
			t.Fatalf("Redact(%q): Parse lo acepta pero Redact no", raw)
		}
		red, err := url.Parse(Redact(raw))
		if err != nil {
			t.Fatalf("Redact(%q) no es una URL: %v", raw, err)
		}
		if got, _ := red.User.Password(); got == pw {
			t.Fatalf("Redact(%q) = %q filtra la clave", raw, red)
		}
	})
}
