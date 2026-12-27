// Package passwords implementa ports.PasswordHasher con bcrypt.
package passwords

import (
	"golang.org/x/crypto/bcrypt"

	"github.com/pabloalaniz/portero/internal/ports"
)

// Bcrypt hashea con bcrypt. Cost 0 usa bcrypt.DefaultCost.
type Bcrypt struct{ Cost int }

var _ ports.PasswordHasher = Bcrypt{}

// Hash implementa ports.PasswordHasher.
func (b Bcrypt) Hash(password string) (string, error) {
	cost := b.Cost
	if cost == 0 {
		cost = bcrypt.DefaultCost + 2 // 12
	}
	h, err := bcrypt.GenerateFromPassword([]byte(password), cost)
	return string(h), err
}

// Verify implementa ports.PasswordHasher.
func (Bcrypt) Verify(hash, password string) error {
	return bcrypt.CompareHashAndPassword([]byte(hash), []byte(password))
}
