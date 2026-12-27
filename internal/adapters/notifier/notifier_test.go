package notifier

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/pabloalaniz/portero/internal/domain"
)

func sampleAlert(nNew int) domain.Alert {
	ref := func(id string, price float64) domain.ListingSummary {
		return domain.ListingSummary{
			ID: id, URL: "https://www.portal.test/propiedades/x-" + id + ".html",
			Title: "Depto   2 amb\ncon balcón", Neighborhood: "Palermo", Price: price, Currency: domain.CurrencyUSD,
		}
	}
	ch := domain.Changes{RunID: 7}
	for i := range nNew {
		ch.New = append(ch.New, ref("4000000"+string(rune('0'+i%10)), 120_000))
	}
	ch.PriceChanges = []domain.PriceChange{{ListingSummary: ref("40000100", 95_000), Kind: "price", Previous: 100_000, Current: 95_000}}
	ch.Delisted = []domain.ListingSummary{ref("40000200", 0)}
	return domain.Alert{
		Search: "2amb-palermo", SearchURL: "https://www.portal.test/departamentos-venta-palermo.html",
		RunID: 7, At: time.Date(2026, 11, 2, 10, 0, 0, 0, time.UTC), Changes: ch,
	}
}

func TestText(t *testing.T) {
	got := Text(sampleAlert(12), 10)
	for _, want := range []string{
		"Portero · 2amb-palermo: 12 nuevos, 1 cambio de precio, 1 baja\n",
		"https://www.portal.test/departamentos-venta-palermo.html\n",
		"Nuevos (12)\n• USD 120.000 · Palermo · Depto 2 amb con balcón\n  https://www.portal.test/propiedades/x-40000000.html",
		"  y 2 más\n",
		"• USD 100.000 → USD 95.000 (-5.0%) Depto 2 amb con balcón",
		"Dados de baja (1)\n• consultar · Palermo",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("falta %q en:\n%s", want, got)
		}
	}
	if n := strings.Count(got, "\n• USD 120.000"); n != 10 {
		t.Errorf("listó %d nuevos, want 10", n)
	}
}

func TestWriter(t *testing.T) {
	var buf bytes.Buffer
	if err := NewWriter(&buf, 0).Notify(context.Background(), sampleAlert(1)); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(buf.String(), "Portero · 2amb-palermo: 1 nuevo,") {
		t.Errorf("salida=%q", buf.String())
	}
}

type captured struct {
	path, sig string
	body      []byte
}

func capture(t *testing.T, status int, reply string) (*httptest.Server, *captured) {
	t.Helper()
	c := &captured{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c.path, c.sig = r.URL.Path, r.Header.Get(SignatureHeader)
		c.body, _ = io.ReadAll(r.Body)
		w.WriteHeader(status)
		_, _ = io.WriteString(w, reply)
	}))
	t.Cleanup(srv.Close)
	return srv, c
}

func TestWebhookSigned(t *testing.T) {
	srv, c := capture(t, http.StatusNoContent, "")
	n, err := NewWebhook(WebhookOptions{URL: srv.URL + "/hook", Secret: "s3cr3t"})
	if err != nil {
		t.Fatal(err)
	}
	if err := n.Notify(context.Background(), sampleAlert(1)); err != nil {
		t.Fatal(err)
	}
	if c.sig != Sign("s3cr3t", c.body) || !strings.HasPrefix(c.sig, "sha256=") {
		t.Errorf("firma=%q", c.sig)
	}
	var p WebhookPayload
	if err := json.Unmarshal(c.body, &p); err != nil {
		t.Fatal(err)
	}
	if p.Search != "2amb-palermo" || p.RunID != 7 || len(p.Changes.New) != 1 || !strings.Contains(p.Text, "1 nuevo") {
		t.Errorf("payload=%+v", p)
	}
}

func TestWebhookUnsignedAndErrors(t *testing.T) {
	srv, c := capture(t, http.StatusInternalServerError, "boom")
	n, _ := NewWebhook(WebhookOptions{URL: srv.URL})
	err := n.Notify(context.Background(), sampleAlert(1))
	if err == nil || !strings.Contains(err.Error(), "HTTP 500: boom") {
		t.Errorf("err=%v", err)
	}
	if c.sig != "" {
		t.Errorf("sin secret no se firma: %q", c.sig)
	}
	if _, err := NewWebhook(WebhookOptions{}); err == nil {
		t.Error("sin url debería fallar")
	}
}

func TestTelegram(t *testing.T) {
	srv, c := capture(t, http.StatusOK, `{"ok":true,"result":{}}`)
	n, err := NewTelegram(TelegramOptions{Token: "123:ABC", ChatID: "-100", APIURL: srv.URL + "/"})
	if err != nil {
		t.Fatal(err)
	}
	if err := n.Notify(context.Background(), sampleAlert(500)); err != nil {
		t.Fatal(err)
	}
	if c.path != "/bot123:ABC/sendMessage" {
		t.Errorf("path=%q", c.path)
	}
	var m struct {
		ChatID string `json:"chat_id"`
		Text   string `json:"text"`
	}
	if err := json.Unmarshal(c.body, &m); err != nil || m.ChatID != "-100" || len([]rune(m.Text)) > telegramMaxLen {
		t.Errorf("mensaje=%+v err=%v", m, err)
	}
}

// Los errores no pueden filtrar el token (va en la URL).
func TestTelegramErrorsHideToken(t *testing.T) {
	srv, _ := capture(t, http.StatusUnauthorized, `{"ok":false,"description":"Unauthorized"}`)
	n, _ := NewTelegram(TelegramOptions{Token: "999:SECRET", ChatID: "1", APIURL: srv.URL})
	err := n.Notify(context.Background(), sampleAlert(1))
	if err == nil || strings.Contains(err.Error(), "SECRET") || !strings.Contains(err.Error(), "401") {
		t.Errorf("err=%v", err)
	}
	srv.Close()
	err = n.Notify(context.Background(), sampleAlert(1))
	if err == nil || strings.Contains(err.Error(), "SECRET") {
		t.Errorf("error de red con token: %v", err)
	}
	ok200, _ := capture(t, http.StatusOK, `{"ok":false}`)
	n, _ = NewTelegram(TelegramOptions{Token: "999:SECRET", ChatID: "1", APIURL: ok200.URL})
	if err := n.Notify(context.Background(), sampleAlert(1)); err == nil {
		t.Error("ok:false debería fallar")
	}
	if _, err := NewTelegram(TelegramOptions{Token: "x"}); err == nil {
		t.Error("sin chat_id debería fallar")
	}
}

func TestSlack(t *testing.T) {
	srv, c := capture(t, http.StatusOK, "ok")
	n, err := NewSlack(SlackOptions{WebhookURL: srv.URL + "/services/T/B/X"})
	if err != nil {
		t.Fatal(err)
	}
	if err := n.Notify(context.Background(), sampleAlert(2)); err != nil {
		t.Fatal(err)
	}
	var m struct {
		Text   string `json:"text"`
		Mrkdwn bool   `json:"mrkdwn"`
	}
	if err := json.Unmarshal(c.body, &m); err != nil || !strings.Contains(m.Text, "2 nuevos") || m.Mrkdwn {
		t.Errorf("mensaje=%+v err=%v", m, err)
	}
	bad, _ := capture(t, http.StatusNotFound, "no_service")
	n, _ = NewSlack(SlackOptions{WebhookURL: bad.URL + "/services/SECRET"})
	if err := n.Notify(context.Background(), sampleAlert(1)); err == nil || strings.Contains(err.Error(), "SECRET") {
		t.Errorf("err=%v", err)
	}
	if _, err := NewSlack(SlackOptions{}); err == nil {
		t.Error("sin url debería fallar")
	}
}

func TestMoney(t *testing.T) {
	for v, want := range map[float64]string{0: "consultar", 999: "USD 999", 1000: "USD 1.000", 1234567: "USD 1.234.567"} {
		if got := Money(v, domain.CurrencyUSD); got != want {
			t.Errorf("Money(%v)=%q", v, got)
		}
	}
	if Money(5, "") != "5" {
		t.Error("sin moneda")
	}
}
