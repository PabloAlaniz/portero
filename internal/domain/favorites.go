package domain

import (
	"fmt"
	"strings"
	"time"
	"unicode/utf8"
)

// DefaultFavoriteList es el nombre de la lista que se crea sola la primera
// vez que un usuario marca un aviso.
const DefaultFavoriteList = "Favoritos"

// FavoriteList es una lista de avisos de un usuario.
type FavoriteList struct {
	ID        int64     `json:"id"`
	UserID    int64     `json:"user_id"`
	Name      string    `json:"name"`
	CreatedAt time.Time `json:"created_at"`
	Count     int       `json:"count"`
}

// ValidateFavoriteListName limpia y valida el nombre de una lista.
func ValidateFavoriteListName(name string) (string, error) {
	name = strings.Join(strings.Fields(name), " ")
	if n := utf8.RuneCountInString(name); n == 0 || n > 60 {
		return "", fmt.Errorf("%w: el nombre de la lista debe tener entre 1 y 60 caracteres", ErrInvalidFilter)
	}
	return name, nil
}

// FavoriteItem es un aviso dentro de una lista, con su estado actual y el
// precio que tenía al guardarlo.
type FavoriteItem struct {
	ListingRow
	AddedAt       time.Time `json:"added_at"`
	AddedPrice    float64   `json:"added_price,omitempty"`
	AddedCurrency Currency  `json:"added_currency,omitempty"`
	Note          string    `json:"note,omitempty"`
}

// ChangeSinceAdded es la variación de precio desde que se guardó (0 si no
// hay precio o cambió la moneda).
func (f FavoriteItem) ChangeSinceAdded() float64 {
	if f.AddedPrice <= 0 || f.Price <= 0 || f.AddedCurrency != f.Currency {
		return 0
	}
	return (f.Price - f.AddedPrice) / f.AddedPrice * 100
}
