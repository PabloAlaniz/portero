package main

import (
	"bytes"
	"context"
	"strings"
	"testing"
)

func TestUpdateNotice(t *testing.T) {
	latest := func(v string) func(context.Context) string {
		return func(context.Context) string { return v }
	}
	asked := false
	spy := func(context.Context) string { asked = true; return "9.9.9" }
	cases := []struct {
		name, command, current string
		check                  func(context.Context) string
		env                    string
		want                   bool
	}{
		{"hay una más nueva", "search", "0.1.2", latest("0.2.1"), "", true},
		{"al día", "crawl", "0.2.1", latest("0.2.1"), "", false},
		{"sin respuesta", "doctor", "0.2.1", latest(""), "", false},
		{"comando de servidor", "serve", "0.1.2", spy, "", false},
		{"build local", "search", "dev", spy, "", false},
		{"apagado por entorno", "search", "0.1.2", spy, "1", false},
	}
	for _, c := range cases {
		t.Setenv(noUpdateCheckEnv, c.env)
		var out bytes.Buffer
		updateNotice(context.Background(), &out, c.command, c.current, c.check)
		if got := strings.Contains(out.String(), "versión nueva"); got != c.want {
			t.Errorf("%s: aviso=%v (%q), quiero %v", c.name, got, out.String(), c.want)
		}
	}
	if asked {
		t.Error("no tiene que consultar cuando el comando, la versión o el entorno no lo piden")
	}
}
