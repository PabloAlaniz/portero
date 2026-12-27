package domain

import (
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"
)

// Role es el rol de un usuario del servidor.
type Role string

const (
	// RoleAdmin administra la cobertura, los jobs y los usuarios.
	RoleAdmin Role = "admin"
	// RoleUser guarda sus búsquedas y consulta la base.
	RoleUser Role = "user"
)

// User es un usuario del servidor.
type User struct {
	ID         int64      `json:"id"`
	Email      string     `json:"email"`
	Name       string     `json:"name,omitempty"`
	Role       Role       `json:"role"`
	CreatedAt  time.Time  `json:"created_at"`
	DisabledAt *time.Time `json:"disabled_at,omitempty"`
}

// IsAdmin indica si el usuario administra el servidor.
func (u User) IsAdmin() bool { return u.Role == RoleAdmin }

// Active indica si el usuario puede iniciar sesión.
func (u User) Active() bool { return u.DisabledAt == nil }

// DisplayName es el nombre o, si no tiene, el email.
func (u User) DisplayName() string {
	if u.Name != "" {
		return u.Name
	}
	return u.Email
}

// MinPasswordLen es el largo mínimo de una contraseña.
const MinPasswordLen = 10

// ErrInvalidUser indica datos de usuario inválidos.
var ErrInvalidUser = errors.New("usuario inválido")

// NormalizeEmail valida un email y lo pasa a minúsculas.
func NormalizeEmail(s string) (string, error) {
	s = strings.ToLower(strings.TrimSpace(s))
	at := strings.LastIndexByte(s, '@')
	if at < 1 || at == len(s)-1 || strings.ContainsAny(s, " \t\r\n") || len(s) > 254 {
		return "", fmt.Errorf("%w: email %q", ErrInvalidUser, s)
	}
	return s, nil
}

// ValidatePassword verifica el largo de una contraseña nueva.
func ValidatePassword(p string) error {
	if n := utf8.RuneCountInString(p); n < MinPasswordLen {
		return fmt.Errorf("%w: la contraseña necesita al menos %d caracteres", ErrInvalidUser, MinPasswordLen)
	}
	if len(p) > 72 { // límite de bcrypt
		return fmt.Errorf("%w: la contraseña no puede pasar de 72 bytes", ErrInvalidUser)
	}
	return nil
}

// ParseRole valida un rol.
func ParseRole(s string) (Role, error) {
	switch Role(strings.ToLower(strings.TrimSpace(s))) {
	case RoleAdmin:
		return RoleAdmin, nil
	case RoleUser, "":
		return RoleUser, nil
	}
	return "", fmt.Errorf("%w: rol %q (admin | user)", ErrInvalidUser, s)
}

// Session es una sesión iniciada.
type Session struct {
	UserID    int64     `json:"user_id"`
	CSRF      string    `json:"-"` // token anti-CSRF de la sesión
	CreatedAt time.Time `json:"created_at"`
	ExpiresAt time.Time `json:"expires_at"`
}

// SavedSearch es una búsqueda guardada por un usuario: un filtro sobre la
// base compartida (no dispara scraping propio).
type SavedSearch struct {
	ID        int64         `json:"id"`
	UserID    int64         `json:"user_id"`
	Name      string        `json:"name"`
	Filter    ListingFilter `json:"filter"`
	CreatedAt time.Time     `json:"created_at"`
	UpdatedAt time.Time     `json:"updated_at"`
}

// Validate verifica nombre y filtro.
func (s SavedSearch) Validate() error {
	n := utf8.RuneCountInString(strings.TrimSpace(s.Name))
	if n == 0 || n > 120 {
		return fmt.Errorf("%w: el nombre debe tener entre 1 y 120 caracteres", ErrInvalidFilter)
	}
	return s.Filter.Validate()
}
