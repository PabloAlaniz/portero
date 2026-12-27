package jsobject

import (
	"encoding/json"
	"testing"
)

// FuzzToJSON: nunca entra en pánico y, si no devuelve error, la salida es JSON
// válido (es lo que después consume encoding/json en los parsers).
func FuzzToJSON(f *testing.F) {
	for _, s := range []string{
		`{a: 1}`, `{'a': 'b', c: [1, 2,], d: {e: null,},}`, `[1, "x", true, undefined]`,
		`{s: "con \"escape\" y \u00e1", t: 'it\'s'}`, `{/* c */ a: 1 // c
		}`, `{lat: mapLat}`, `{`, `}`, `{a: "\u12"}`, `{"a": -3.5e2}`,
	} {
		f.Add([]byte(s))
	}
	vars := map[string]string{"mapLat": "LTM0LjU="}
	f.Fuzz(func(t *testing.T, src []byte) {
		out, err := ToJSON(src, vars)
		if err != nil {
			return
		}
		if !json.Valid(out) {
			t.Fatalf("ToJSON(%q) = %q: JSON inválido", src, out)
		}
	})
}
