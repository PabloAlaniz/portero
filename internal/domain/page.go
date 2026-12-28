package domain

// Paging describe la paginación de una búsqueda.
type Paging struct {
	Total       int `json:"total"`
	TotalPages  int `json:"total_pages"`
	CurrentPage int `json:"current_page"`
}

// TotalPagesFor calcula la cantidad de páginas para un total de avisos con
// pageSize avisos por página (lo fija cada fuente).
func TotalPagesFor(total, pageSize int) int {
	if total <= 0 || pageSize <= 0 {
		return 0
	}
	return (total + pageSize - 1) / pageSize
}

// SearchResultPage es una página de resultados ya parseada.
type SearchResultPage struct {
	URL      string    `json:"url"`
	Listings []Listing `json:"listings"`
	Paging   Paging    `json:"paging"`
	Parser   string    `json:"parser"`
	// Fallback indica que la página la resolvió un parser de respaldo porque
	// el principal falló: suele ser la primera señal de un cambio en el HTML.
	Fallback bool `json:"fallback,omitempty"`
}
