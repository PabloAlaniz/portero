package notifier

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/pabloalaniz/portero/internal/domain"
	"github.com/pabloalaniz/portero/internal/ports"
)

var (
	_ ports.OpsNotifier = (*Writer)(nil)
	_ ports.OpsNotifier = (*Telegram)(nil)
	_ ports.OpsNotifier = (*Slack)(nil)
	_ ports.OpsNotifier = (*Webhook)(nil)
)

// OpsText es el texto de un evento de operación.
func OpsText(e domain.OpsEvent) string {
	var b strings.Builder
	when := func(t *time.Time) string {
		if t == nil {
			return "–"
		}
		return t.Local().Format("02/01 15:04")
	}
	switch e.Kind {
	case domain.OpsUnitFailing:
		fmt.Fprintf(&b, "⚠️ Portero · la unidad %s lleva %d fallas seguidas (%s).", e.Unit, e.Failures, statusText(e.Status))
		if e.Error != "" {
			fmt.Fprintf(&b, "\nÚltimo error: %s", oneLine(e.Error, 300))
		}
		fmt.Fprintf(&b, "\nPróximo intento: %s. No se vuelve a avisar hasta que se recupere.", when(e.NextRunAt))
	case domain.OpsUnitRecovered:
		fmt.Fprintf(&b, "✅ Portero · la unidad %s volvió a andar.", e.Unit)
	case domain.OpsBackupStale:
		if e.LastBackupAt == nil {
			fmt.Fprintf(&b, "⚠️ Portero · no hay ningún backup de la base (se espera uno cada %s).", e.MaxAge)
		} else {
			fmt.Fprintf(&b, "⚠️ Portero · el último backup de la base es del %s (más de %s).", when(e.LastBackupAt), e.MaxAge)
		}
		b.WriteString("\nRevisá el servicio backup del docker compose.")
	case domain.OpsBackupRecovered:
		fmt.Fprintf(&b, "✅ Portero · hay un backup nuevo de la base (%s).", when(e.LastBackupAt))
	case domain.OpsPageFailing:
		fmt.Fprintf(&b, "⚠️ Portero · la página %s falló %d revisiones seguidas (%s).", e.Page, e.Failures, oneLine(e.Error, 200))
		b.WriteString("\nNo se vuelve a avisar hasta que se recupere.")
	case domain.OpsPageRecovered:
		fmt.Fprintf(&b, "✅ Portero · la página %s volvió a responder.", e.Page)
	case domain.OpsTest:
		b.WriteString("🔔 Portero · prueba de alertas: el canal funciona.")
	default:
		fmt.Fprintf(&b, "Portero · %s", e.Kind)
	}
	return b.String()
}

func statusText(s domain.JobStatus) string {
	switch s {
	case domain.JobBlocked:
		return "bloqueada por el anti-bot"
	case domain.JobFailed:
		return "con error"
	}
	return string(s)
}

// NotifyOps implementa ports.OpsNotifier.
func (n *Writer) NotifyOps(_ context.Context, e domain.OpsEvent) error {
	n.mu.Lock()
	defer n.mu.Unlock()
	_, err := fmt.Fprintf(n.w, "%s\n\n", OpsText(e))
	return err
}

// NotifyOps implementa ports.OpsNotifier.
func (n *Telegram) NotifyOps(ctx context.Context, e domain.OpsEvent) error {
	return n.send(ctx, OpsText(e))
}

// NotifyOps implementa ports.OpsNotifier.
func (n *Slack) NotifyOps(ctx context.Context, e domain.OpsEvent) error {
	body, err := json.Marshal(map[string]any{"text": truncateRunes(OpsText(e), slackMaxLen), "mrkdwn": false})
	if err != nil {
		return err
	}
	_, err = postJSON(ctx, n.c, n.o.WebhookURL, body, nil)
	return err
}

// OpsPayload es el cuerpo del webhook para un evento de operación.
type OpsPayload struct {
	Ops  domain.OpsEvent `json:"ops"`
	Text string          `json:"text"`
}

// NotifyOps implementa ports.OpsNotifier.
func (n *Webhook) NotifyOps(ctx context.Context, e domain.OpsEvent) error {
	body, err := json.Marshal(OpsPayload{Ops: e, Text: OpsText(e)})
	if err != nil {
		return err
	}
	_, err = postJSON(ctx, n.c, n.o.URL, body, signatureHeaders(n.o.Secret, body))
	return err
}
