package notifier

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/pabloalaniz/portero/internal/domain"
	"github.com/pabloalaniz/portero/internal/ports"
)

// TelegramAPI es la base de la Bot API.
const TelegramAPI = "https://api.telegram.org"

// telegramMaxLen es el largo máximo de un mensaje de Telegram.
const telegramMaxLen = 4096

// TelegramOptions configura el bot.
type TelegramOptions struct {
	Token    string // token del bot (@BotFather)
	ChatID   string // id del chat, grupo o canal (@canal o número)
	APIURL   string // vacío = TelegramAPI (otro valor: tests o un Bot API server propio)
	Timeout  time.Duration
	MaxItems int
}

// Telegram manda la alerta con sendMessage de la Bot API.
type Telegram struct {
	o TelegramOptions
	c *http.Client
}

var _ ports.Notifier = (*Telegram)(nil)

// NewTelegram valida las opciones y crea el notificador.
func NewTelegram(o TelegramOptions) (*Telegram, error) {
	if o.Token == "" || o.ChatID == "" {
		return nil, errors.New("telegram: faltan token y chat_id")
	}
	if o.APIURL == "" {
		o.APIURL = TelegramAPI
	}
	o.APIURL = strings.TrimSuffix(o.APIURL, "/")
	return &Telegram{o: o, c: newClient(o.Timeout)}, nil
}

// Name implementa ports.Notifier.
func (*Telegram) Name() string { return "telegram" }

// Notify implementa ports.Notifier. El texto va sin parse_mode: así no hay
// que escapar los títulos de los avisos.
func (n *Telegram) Notify(ctx context.Context, a domain.Alert) error {
	return n.send(ctx, Text(a, n.o.MaxItems))
}

// send manda un mensaje de texto al chat.
func (n *Telegram) send(ctx context.Context, text string) error {
	body, err := json.Marshal(map[string]any{
		"chat_id":                  n.o.ChatID,
		"text":                     truncateRunes(text, telegramMaxLen),
		"disable_web_page_preview": true,
	})
	if err != nil {
		return err
	}
	resp, err := postJSON(ctx, n.c, n.o.APIURL+"/bot"+n.o.Token+"/sendMessage", body, nil)
	if err != nil {
		return err
	}
	var r struct {
		OK          bool   `json:"ok"`
		Description string `json:"description"`
	}
	if err := json.Unmarshal(resp, &r); err != nil || !r.OK {
		return fmt.Errorf("respuesta inesperada de Telegram: %s", truncateRunes(string(resp), 200))
	}
	return nil
}
