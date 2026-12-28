package web

import (
	"fmt"
	"strings"
	"sync/atomic"

	"github.com/pabloalaniz/portero/internal/domain"
	"github.com/pabloalaniz/portero/internal/ports"
)

// sourceNames son los nombres visibles de las fuentes ("zonaprop" → "Zonaprop").
// Los fija SetSources y las plantillas los leen con sourceName.
var sourceNames atomic.Pointer[map[domain.SourceID]string]

// SetSources registra las fuentes que muestran las plantillas (web y web
// local). Lo llama quien arma la web, con las fuentes del catálogo.
func SetSources(infos []ports.SourceInfo) {
	m := make(map[domain.SourceID]string, len(infos))
	for _, i := range infos {
		m[i.ID] = i.Name
	}
	sourceNames.Store(&m)
}

// SourceName devuelve el nombre de la fuente de una clave "fuente/id" (o de
// un id de fuente). Sin nombre registrado, «la fuente».
func SourceName(keyOrID any) string {
	id, _, _ := strings.Cut(fmt.Sprint(keyOrID), "/")
	if m := sourceNames.Load(); m != nil {
		if n := (*m)[domain.SourceID(id)]; n != "" {
			return n
		}
	}
	return "la fuente"
}

// SourceListingID devuelve el id del aviso en su fuente a partir de la clave.
func SourceListingID(key string) string {
	if _, id, ok := strings.Cut(key, "/"); ok {
		return id
	}
	return key
}
