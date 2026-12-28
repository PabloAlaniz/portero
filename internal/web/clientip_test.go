package web

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestClientIP(t *testing.T) {
	cases := []struct {
		name  string
		trust bool
		xff   []string
		want  string
	}{
		{"sin proxy ignora el header", false, []string{"1.1.1.1"}, "192.0.2.1"},
		{"sin header", true, nil, "192.0.2.1"},
		{"una entrada", true, []string{"203.0.113.7"}, "203.0.113.7"},
		// El cliente manda "6.6.6.6" y el proxy agrega la IP real al final.
		{"entrada inventada por el cliente", true, []string{"6.6.6.6, 203.0.113.7"}, "203.0.113.7"},
		{"header repetido", true, []string{"6.6.6.6", "203.0.113.7"}, "203.0.113.7"},
		{"espacios y comas sobrantes", true, []string{" 6.6.6.6 , 203.0.113.7 , "}, "203.0.113.7"},
		{"header vacío", true, []string{""}, "192.0.2.1"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s := &Server{d: Deps{TrustProxy: c.trust}}
			r := httptest.NewRequest(http.MethodGet, "/", nil)
			r.RemoteAddr = "192.0.2.1:4567"
			for _, v := range c.xff {
				r.Header.Add("X-Forwarded-For", v)
			}
			if got := s.clientIP(r); got != c.want {
				t.Errorf("clientIP=%q, quería %q", got, c.want)
			}
		})
	}
}
