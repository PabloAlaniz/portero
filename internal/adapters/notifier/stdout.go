package notifier

import (
	"context"
	"fmt"
	"io"
	"sync"

	"github.com/pabloalaniz/portero/internal/domain"
	"github.com/pabloalaniz/portero/internal/ports"
)

// Writer escribe las alertas como texto en un io.Writer (stdout).
type Writer struct {
	mu       sync.Mutex
	w        io.Writer
	maxItems int
}

var _ ports.Notifier = (*Writer)(nil)

// NewWriter crea el notificador; maxItems <= 0 = DefaultMaxItems.
func NewWriter(w io.Writer, maxItems int) *Writer { return &Writer{w: w, maxItems: maxItems} }

// Name implementa ports.Notifier.
func (*Writer) Name() string { return "stdout" }

// Notify implementa ports.Notifier.
func (n *Writer) Notify(_ context.Context, a domain.Alert) error {
	n.mu.Lock()
	defer n.mu.Unlock()
	_, err := fmt.Fprintf(n.w, "%s\n\n", Text(a, n.maxItems))
	return err
}
