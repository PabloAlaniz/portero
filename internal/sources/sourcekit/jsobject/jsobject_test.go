package jsobject

import (
	"encoding/json"
	"testing"

	"github.com/pabloalaniz/portero/internal/testutil"
)

func TestToJSONTolerant(t *testing.T) {
	src := []byte(`const mapLatOf = "LTM0LjU=";
	const info = {
		'id' : '1',            // comentario
		name: "con \"comillas\" y 'simples'",
		'txt': 'it\'s ok',
		lat: mapLatOf,
		missing: someVar,
		n: -3.5, ok: true, nada: undefined,
		/* bloque */ list: [1, 2, 3,],
		nested: {'a': {b: 'c',},},
	};`)
	vars := map[string]string{}
	if v, ok := StringVar(src, "mapLatOf"); ok {
		vars["mapLatOf"] = v
	}
	raw, err := Extract(src, "info", vars)
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatal(err)
	}
	if m["id"] != "1" || m["name"] != `con "comillas" y 'simples'` || m["txt"] != "it's ok" ||
		m["lat"] != "LTM0LjU=" || m["missing"] != nil || m["n"] != -3.5 || m["ok"] != true {
		t.Errorf("conversión inesperada: %v", m)
	}
	if len(m["list"].([]any)) != 3 || m["nested"].(map[string]any)["a"].(map[string]any)["b"] != "c" {
		t.Errorf("anidados: %v", m)
	}
}

func TestVars(t *testing.T) {
	src := []byte("const usersViews =  208;\nconst antiquity =  'Publicado hace 12 días';")
	if v, ok := NumberVar(src, "usersViews"); !ok || v != 208 {
		t.Error("NumberVar")
	}
	if s, ok := StringVar(src, "antiquity"); !ok || s != "Publicado hace 12 días" {
		t.Errorf("StringVar=%q", s)
	}
	if _, err := Extract(src, "nope", nil); err == nil {
		t.Error("debería fallar")
	}
}

func TestAvisoInfoFromFixture(t *testing.T) {
	body := testutil.Fixture(t, testutil.Detail)
	raw, err := Extract(body, "avisoInfo", nil)
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatal(err)
	}
	if m["idAviso"] != "48845214" {
		t.Errorf("idAviso=%v", m["idAviso"])
	}
}
