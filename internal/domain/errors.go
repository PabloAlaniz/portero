package domain

import "errors"

// Errores de dominio.
var (
	ErrInvalidListing = errors.New("aviso inválido: falta el id o la fuente")
)
