package ports

import "errors"

// ErrNoData indica que una fuente no encontró sus datos en el HTML (p. ej.
// falta el JSON embebido que usa su parser principal). Un parser compuesto lo
// usa para pasar al siguiente.
var ErrNoData = errors.New("el parser no encontró datos en la página")
