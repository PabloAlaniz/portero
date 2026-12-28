package domain

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"slices"
	"time"
)

// Aportes de la comunidad: quien corre la herramienta en su computadora puede
// subir a una web compartida los avisos que encontró en sus propias búsquedas.
// El servidor nunca le pide nada: solo recibe lo que el usuario eligió buscar.

// Errores de aportes.
var (
	ErrContributorUnknown  = errors.New("clave de aportante desconocida o deshabilitada")
	ErrContributionInvalid = errors.New("aporte inválido")
	// ErrContributionUnverified: el servidor no pudo verificar el aporte
	// contra el sitio en este momento. No es culpa del aporte: se reintenta.
	ErrContributionUnverified = errors.New("no se pudo verificar el aporte contra el sitio; se reintenta más tarde")
)

// ContributionLine es una línea del formato de subida (JSONL comprimido con
// gzip). El orden esperado es: una línea "meta", cualquier cantidad de
// "listing" y "evidence", y una línea "end". Sin "end" el aporte se
// considera truncado y se descarta.
type ContributionLine struct {
	Type     string            `json:"type"` // meta | listing | evidence | end
	Meta     *ContributionMeta `json:"meta,omitempty"`
	Listing  *Listing          `json:"listing,omitempty"`
	Evidence *Evidence         `json:"evidence,omitempty"`
	End      *ContributionEnd  `json:"end,omitempty"`
}

// Tipos de línea.
const (
	LineMeta     = "meta"
	LineListing  = "listing"
	LineEvidence = "evidence"
	LineEnd      = "end"
)

// ContributionMeta describe la corrida que generó el aporte. No lleva datos
// de quien aporta.
type ContributionMeta struct {
	// Source es la fuente de la que salieron los avisos (vacío = la fuente
	// por defecto del servidor).
	Source SourceID `json:"source,omitempty"`
	// SearchKey identifica la búsqueda (operación × tipo × ubicación × filtros).
	SearchKey string `json:"search_key"`
	// Command es el comando que la generó: search | crawl | watch | detail.
	Command       string    `json:"command,omitempty"`
	ClientVersion string    `json:"client_version,omitempty"`
	StartedAt     time.Time `json:"started_at"`
}

// ContributionEnd cierra el aporte.
type ContributionEnd struct {
	// Complete: se recorrió la búsqueda entera (sirve para detectar bajas).
	Complete   bool      `json:"complete"`
	FinishedAt time.Time `json:"finished_at"`
	Listings   int       `json:"listings"`
	Evidence   int       `json:"evidence"`
}

// Tipos de evidencia.
const (
	EvidenceListingPage = "listing_page"
	EvidenceDetail      = "detail"
)

// Evidence es una página tal como la bajó el cliente. Todas llevan el hash;
// una muestra lleva además el HTML (Body), que el servidor vuelve a parsear
// para comprobar que los avisos subidos son los que dice la página.
type Evidence struct {
	URL       string    `json:"url"`
	Kind      string    `json:"kind"`
	SHA256    string    `json:"sha256"`
	FetchedAt time.Time `json:"fetched_at"`
	// Body es el HTML crudo (en el JSON va en base64). Vacío = solo hash.
	Body []byte `json:"body,omitempty"`
}

// HashBody devuelve el sha256 en hex de un cuerpo.
func HashBody(b []byte) string {
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}

// Contributor es una clave de aportante. Es anónima: el servidor guarda solo
// el hash de la clave.
type Contributor struct {
	ID        int64     `json:"id"`
	CreatedAt time.Time `json:"created_at"`
	Disabled  bool      `json:"disabled"`
	// Contributions y Accepted cuentan los aportes recibidos y aceptados.
	Contributions int `json:"contributions"`
	Accepted      int `json:"accepted"`
}

// Estados de un aporte en el servidor.
const (
	ContributionAccepted    = "accepted"
	ContributionQuarantined = "quarantined"
)

// ContributionReceipt es la respuesta del servidor a un aporte.
type ContributionReceipt struct {
	ID       int64  `json:"id"`
	Status   string `json:"status"`
	Listings int    `json:"listings"`
	// Checked y Mismatched: avisos comparados contra la evidencia re-parseada.
	Checked    int    `json:"checked"`
	Mismatched int    `json:"mismatched"`
	Reason     string `json:"reason,omitempty"`
	// SpotChecked y SpotMismatched: avisos elegidos por el servidor y
	// verificados contra el sitio real.
	SpotChecked    int `json:"spot_checked,omitempty"`
	SpotMismatched int `json:"spot_mismatched,omitempty"`
}

// EvidenceCheck compara los avisos que dice la página (re-parseada por el
// servidor) con los que subió el cliente.
type EvidenceCheck struct {
	Checked    int
	Mismatched int
}

// VerifiedPages son las páginas que el servidor re-parseó: los listados por
// URL y las fichas por id de aviso.
type VerifiedPages struct {
	Listings map[string][]Listing // URL de la página → avisos que muestra
	Details  map[string]Listing   // id → aviso según su ficha
}

// CompareEvidence verifica los avisos subidos contra las páginas re-parseadas.
// Un aviso que dice venir de una página verificada (SearchURL) tiene que
// estar en ella con los mismos precios; uno con ficha verificada, coincidir
// con ella. Los avisos de la página que no se subieron no cuentan: pueden
// faltar por deduplicación, partición por precio o un crawl cortado.
func CompareEvidence(v VerifiedPages, submitted []Listing) EvidenceCheck {
	var c EvidenceCheck
	byURL := make(map[string]map[string]Listing, len(v.Listings))
	for u, ls := range v.Listings {
		m := make(map[string]Listing, len(ls))
		for _, l := range ls {
			m[l.ID] = l
		}
		byURL[u] = m
	}
	for _, s := range submitted {
		if page, ok := byURL[s.SearchURL]; ok && s.SearchURL != "" {
			c.Checked++
			p, found := page[s.ID]
			// Si el aviso tiene ficha, sus precios pueden venir de ella: se
			// compara con la ficha si está verificada, si no con la tarjeta.
			if d, ok := v.Details[s.ID]; ok {
				p, found = d, true
			}
			if !found || !samePrices(p.Prices, s.Prices) {
				c.Mismatched++
			}
			continue
		}
		if d, ok := v.Details[s.ID]; ok {
			c.Checked++
			if !samePrices(d.Prices, s.Prices) {
				c.Mismatched++
			}
		}
	}
	return c
}

func samePrices(a, b []Price) bool {
	norm := func(ps []Price) []Price {
		out := make([]Price, 0, len(ps))
		for _, p := range ps {
			if !p.IsZero() {
				out = append(out, p)
			}
		}
		slices.SortFunc(out, func(x, y Price) int {
			switch {
			case x.Operation != y.Operation:
				return compareStr(string(x.Operation), string(y.Operation))
			case x.Currency != y.Currency:
				return compareStr(string(x.Currency), string(y.Currency))
			case x.Amount < y.Amount:
				return -1
			case x.Amount > y.Amount:
				return 1
			}
			return 0
		})
		return out
	}
	return slices.Equal(norm(a), norm(b))
}

func compareStr(a, b string) int {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	}
	return 0
}

// AcceptEvidence decide si un aporte se acepta: tiene que traer al menos una
// página verificable y casi todo lo comparado tiene que coincidir.
// maxMismatch es la fracción tolerada (p. ej. 0.05 para avisos que cambiaron
// entre que se bajó la página y se subió).
func AcceptEvidence(c EvidenceCheck, maxMismatch float64) (bool, string) {
	if c.Checked == 0 {
		return false, "sin evidencia verificable"
	}
	if float64(c.Mismatched) > maxMismatch*float64(c.Checked) {
		return false, "los avisos no coinciden con las páginas"
	}
	return true, ""
}

// Topes de tamaño de un aviso aportado. Son varias veces lo que trae un aviso
// real: acotan lo que un aporte puede ocupar en memoria y en la base, y lo
// que se muestra en una ficha.
const (
	maxListingText  = 600   // título, resumen, dirección, nombres
	maxListingDesc  = 30000 // descripción
	maxListingURL   = 2048
	maxListingItems = 300 // fotos, amenities, características extra
)

// OversizedField devuelve el primer campo de un aviso aportado que pasa los
// topes de tamaño.
func OversizedField(l Listing) (string, bool) {
	texts := []struct {
		name string
		v    string
		max  int
	}{
		{"id", l.ID, 64},
		{"url", l.URL, maxListingURL},
		{"search_url", l.SearchURL, maxListingURL},
		{"title", l.Title, maxListingText},
		{"summary", l.Summary, maxListingText},
		{"description", l.Description, maxListingDesc},
		{"property_type", l.PropertyType, maxListingText},
		{"posting_type", l.PostingType, maxListingText},
		{"status", l.Status, maxListingText},
		{"parser", l.Parser, maxListingText},
		{"location.address", l.Location.Address, maxListingText},
		{"location.zone", l.Location.Zone, maxListingText},
		{"location.neighborhood", l.Location.Neighborhood, maxListingText},
		{"location.city", l.Location.City, maxListingText},
		{"location.province", l.Location.Province, maxListingText},
		{"location.raw", l.Location.Raw, maxListingText},
		{"publisher.id", l.Publisher.ID, maxListingText},
		{"publisher.name", l.Publisher.Name, maxListingText},
		{"publisher.url", l.Publisher.URL, maxListingURL},
		{"publisher.logo_url", l.Publisher.LogoURL, maxListingURL},
	}
	for _, t := range texts {
		if len(t.v) > t.max {
			return t.name, true
		}
	}
	lists := []struct {
		name string
		v    []string
		max  int
	}{
		{"photos", l.Photos, maxListingURL},
		{"amenities", l.Amenities, maxListingText},
		{"location.location_ids", l.Location.LocationIDs, maxListingText},
	}
	for _, t := range lists {
		if len(t.v) > maxListingItems {
			return t.name, true
		}
		for _, v := range t.v {
			if len(v) > t.max {
				return t.name, true
			}
		}
	}
	if len(l.Prices) > 20 {
		return "prices", true
	}
	if len(l.Features.Extra) > maxListingItems {
		return "features.extra", true
	}
	for k, v := range l.Features.Extra {
		if len(k) > maxListingText || len(v) > maxListingText {
			return "features.extra", true
		}
	}
	return "", false
}
