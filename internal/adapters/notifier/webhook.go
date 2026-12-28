package notifier

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/pabloalaniz/portero/internal/domain"
	"github.com/pabloalaniz/portero/internal/ports"
)

// SignatureHeader lleva el HMAC-SHA256 del cuerpo cuando se configura Secret.
const SignatureHeader = "X-Portero-Signature"

// signatureHeaders arma los headers de firma, o nil si no hay secreto.
func signatureHeaders(secret string, body []byte) map[string]string {
	if secret == "" {
		return nil
	}
	return map[string]string{SignatureHeader: Sign(secret, body)}
}

// WebhookPayload es el JSON que recibe un webhook genérico.
type WebhookPayload struct {
	domain.Alert
	Text string `json:"text"` // el mismo mensaje que reciben los canales de texto
}

// WebhookOptions configura el webhook.
type WebhookOptions struct {
	URL string
	// Secret, si no está vacío, firma el cuerpo: header
	// X-Portero-Signature: sha256=<hex(HMAC-SHA256(secret, body))>.
	Secret   string
	Timeout  time.Duration
	MaxItems int
}

// Webhook hace un POST JSON con la alerta.
type Webhook struct {
	o WebhookOptions
	c *http.Client
}

var _ ports.Notifier = (*Webhook)(nil)

// NewWebhook valida las opciones y crea el notificador.
func NewWebhook(o WebhookOptions) (*Webhook, error) {
	if o.URL == "" {
		return nil, errors.New("webhook: falta url")
	}
	return &Webhook{o: o, c: newClient(o.Timeout)}, nil
}

// Name implementa ports.Notifier.
func (*Webhook) Name() string { return "webhook" }

// Notify implementa ports.Notifier.
func (n *Webhook) Notify(ctx context.Context, a domain.Alert) error {
	body, err := json.Marshal(WebhookPayload{Alert: a, Text: Text(a, n.o.MaxItems)})
	if err != nil {
		return err
	}
	_, err = postJSON(ctx, n.c, n.o.URL, body, signatureHeaders(n.o.Secret, body))
	return err
}

// Sign calcula la firma que manda el webhook ("sha256=<hex>").
func Sign(secret string, body []byte) string {
	m := hmac.New(sha256.New, []byte(secret))
	m.Write(body)
	return "sha256=" + hex.EncodeToString(m.Sum(nil))
}
