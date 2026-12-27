// Package jsobject extrae objetos literales de JavaScript embebidos en HTML
// (p. ej. `const avisoInfo = {...}` en las fichas de Zonaprop) y los convierte
// a JSON válido: comillas simples, claves sin comillas, comas finales,
// comentarios e identificadores (resueltos con un mapa de variables o null).
package jsobject

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strconv"
)

// ErrNotFound indica que no se encontró la variable.
var ErrNotFound = errors.New("variable JS no encontrada")

// Extract busca `const|let|var <name> = {` y devuelve el objeto como JSON.
// vars resuelve identificadores usados como valores (p. ej. mapLatOf).
func Extract(src []byte, name string, vars map[string]string) ([]byte, error) {
	re := regexp.MustCompile(`(?:const|let|var)\s+` + regexp.QuoteMeta(name) + `\s*=\s*`)
	loc := re.FindIndex(src)
	if loc == nil {
		return nil, fmt.Errorf("%w: %s", ErrNotFound, name)
	}
	i := loc[1]
	if i >= len(src) || (src[i] != '{' && src[i] != '[') {
		return nil, fmt.Errorf("%s no es un objeto literal", name)
	}
	return ToJSON(src[i:], vars)
}

// StringVar devuelve el valor de `const <name> = "..."|'...'`.
func StringVar(src []byte, name string) (string, bool) {
	re := regexp.MustCompile(`(?:const|let|var)\s+` + regexp.QuoteMeta(name) + `\s*=\s*(?:"((?:[^"\\]|\\.)*)"|'((?:[^'\\]|\\.)*)')`)
	m := re.FindSubmatch(src)
	if m == nil {
		return "", false
	}
	if m[1] != nil {
		s, err := strconv.Unquote(`"` + string(m[1]) + `"`)
		if err != nil {
			return string(m[1]), true
		}
		return s, true
	}
	return string(bytes.ReplaceAll(m[2], []byte(`\'`), []byte(`'`))), true
}

// NumberVar devuelve el valor de `const <name> = 123`.
func NumberVar(src []byte, name string) (float64, bool) {
	re := regexp.MustCompile(`(?:const|let|var)\s+` + regexp.QuoteMeta(name) + `\s*=\s*(-?\d+(?:\.\d+)?)`)
	m := re.FindSubmatch(src)
	if m == nil {
		return 0, false
	}
	v, err := strconv.ParseFloat(string(m[1]), 64)
	return v, err == nil
}

// ToJSON convierte el objeto/array JS que empieza en src[0] a JSON.
//
//nolint:gocyclo // máquina de estados de un tokenizer; partirla la vuelve menos legible.
func ToJSON(src []byte, vars map[string]string) ([]byte, error) {
	var out bytes.Buffer
	depth := 0
	i := 0
	n := len(src)
	for i < n {
		c := src[i]
		switch {
		case c == '{' || c == '[':
			depth++
			out.WriteByte(c)
			i++
		case c == '}' || c == ']':
			trimTrailingComma(&out)
			depth--
			out.WriteByte(c)
			i++
			if depth == 0 {
				res := out.Bytes()
				if !json.Valid(res) {
					return nil, errors.New("el objeto convertido no es JSON válido")
				}
				return res, nil
			}
		case c == '"' || c == '\'':
			s, next, err := readString(src, i)
			if err != nil {
				return nil, err
			}
			b, _ := json.Marshal(s)
			out.Write(b)
			i = next
		case c == '/' && i+1 < n && src[i+1] == '/':
			for i < n && src[i] != '\n' {
				i++
			}
		case c == '/' && i+1 < n && src[i+1] == '*':
			end := bytes.Index(src[i+2:], []byte("*/"))
			if end < 0 {
				return nil, errors.New("comentario sin cerrar")
			}
			i += end + 4
		case isIdentStart(c) || c == '-' || (c >= '0' && c <= '9'):
			j := i + 1
			for j < n && (isIdentPart(src[j]) || src[j] == '.') {
				j++
			}
			tok := string(src[i:j])
			k := j
			for k < n && isSpace(src[k]) {
				k++
			}
			if k < n && src[k] == ':' && isIdentStart(c) {
				b, _ := json.Marshal(tok) // clave sin comillas
				out.Write(b)
			} else {
				out.WriteString(valueToken(tok, vars))
			}
			i = j
		case isSpace(c):
			i++
		default: // ':' ',' y otros
			out.WriteByte(c)
			i++
		}
	}
	return nil, errors.New("objeto JS sin cerrar")
}

func valueToken(tok string, vars map[string]string) string {
	switch tok {
	case "true", "false", "null":
		return tok
	case "undefined":
		return "null"
	}
	if _, err := strconv.ParseFloat(tok, 64); err == nil {
		return tok
	}
	if v, ok := vars[tok]; ok {
		b, _ := json.Marshal(v)
		return string(b)
	}
	return "null"
}

func readString(src []byte, i int) (string, int, error) {
	q := src[i]
	var b bytes.Buffer
	j := i + 1
	for j < len(src) {
		c := src[j]
		if c == '\\' && j+1 < len(src) {
			nx := src[j+1]
			switch nx {
			case 'n':
				b.WriteByte('\n')
			case 't':
				b.WriteByte('\t')
			case 'r':
				b.WriteByte('\r')
			case 'u':
				if j+5 < len(src) {
					if r, err := strconv.ParseUint(string(src[j+2:j+6]), 16, 16); err == nil {
						b.WriteRune(rune(r)) //nolint:gosec // G115: r <= 0xFFFF por bitSize 16
						j += 6
						continue
					}
				}
				b.WriteByte(nx)
			default:
				b.WriteByte(nx) // \' \" \\ \/
			}
			j += 2
			continue
		}
		if c == q {
			return b.String(), j + 1, nil
		}
		b.WriteByte(c)
		j++
	}
	return "", 0, errors.New("string JS sin cerrar")
}

func trimTrailingComma(out *bytes.Buffer) {
	b := out.Bytes()
	k := len(b) - 1
	for k >= 0 && isSpace(b[k]) {
		k--
	}
	if k >= 0 && b[k] == ',' {
		out.Truncate(k)
	}
}

func isSpace(c byte) bool      { return c == ' ' || c == '\n' || c == '\t' || c == '\r' }
func isIdentStart(c byte) bool { return c == '_' || c == '$' || (c|0x20 >= 'a' && c|0x20 <= 'z') }
func isIdentPart(c byte) bool  { return isIdentStart(c) || (c >= '0' && c <= '9') }
