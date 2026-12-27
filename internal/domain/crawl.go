package domain

// CrawlNode es una búsqueda pendiente dentro de un crawl (la búsqueda raíz o
// un sub-rango de precio producto de partirla).
type CrawlNode struct {
	Query      SearchQuery `json:"query"`
	NextPage   int         `json:"next_page"`
	TotalPages int         `json:"total_pages"` // 0 = desconocido todavía
	Depth      int         `json:"depth"`
}

// CrawlState es el estado persistible de un crawl, para poder reanudarlo.
type CrawlState struct {
	Frontier  []CrawlNode     `json:"frontier"`
	Seen      map[string]bool `json:"seen"`
	Pages     int             `json:"pages"`
	Listings  int             `json:"listings"`
	Completed bool            `json:"completed"`
	// Total es lo que informa la fuente para la búsqueda raíz (para mostrar
	// el avance; se guarda para que siga valiendo al reanudar).
	Total int `json:"total,omitempty"`
}

// NewCrawlState crea el estado inicial para una búsqueda raíz.
func NewCrawlState(root SearchQuery) CrawlState {
	return CrawlState{
		Frontier: []CrawlNode{{Query: root, NextPage: 1}},
		Seen:     map[string]bool{},
	}
}

// MarkSeen registra un id y devuelve true si era nuevo.
func (s *CrawlState) MarkSeen(id string) bool {
	if s.Seen == nil {
		s.Seen = map[string]bool{}
	}
	if s.Seen[id] {
		return false
	}
	s.Seen[id] = true
	return true
}
