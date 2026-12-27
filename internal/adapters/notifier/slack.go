package notifier

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/pabloalaniz/portero/internal/domain"
	"github.com/pabloalaniz/portero/internal/ports"
)

// slackMaxLen es un largo seguro para el campo text de un mensaje de Slack.
const slackMaxLen = 3900

// SlackOptions configura el incoming webhook.
type SlackOptions struct {
	WebhookURL string // https://hooks.slack.com/services/...
	Timeout    time.Duration
	MaxItems   int
}

// Slack manda la alerta a un incoming webhook de Slack.
type Slack struct {
	o SlackOptions
	c *http.Client
}

var _ ports.Notifier = (*Slack)(nil)

// NewSlack valida las opciones y crea el notificador.
func NewSlack(o SlackOptions) (*Slack, error) {
	if o.WebhookURL == "" {
		return nil, errors.New("slack: falta url (incoming webhook)")
	}
	return &Slack{o: o, c: newClient(o.Timeout)}, nil
}

// Name implementa ports.Notifier.
func (*Slack) Name() string { return "slack" }

// Notify implementa ports.Notifier. Usa mrkdwn desactivado para que los
// títulos con * o _ no se formateen.
func (n *Slack) Notify(ctx context.Context, a domain.Alert) error {
	body, err := json.Marshal(map[string]any{
		"text":   truncateRunes(Text(a, n.o.MaxItems), slackMaxLen),
		"mrkdwn": false,
	})
	if err != nil {
		return err
	}
	_, err = postJSON(ctx, n.c, n.o.WebhookURL, body, nil)
	return err
}
