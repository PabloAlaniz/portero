package notifier

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/pabloalaniz/portero/internal/domain"
)

func TestOpsText(t *testing.T) {
	next := time.Date(2026, 11, 2, 10, 0, 0, 0, time.UTC)
	long := strings.Repeat("x", 400) + "\nsegunda línea"
	cases := []struct {
		name string
		e    domain.OpsEvent
		want []string
		not  []string
	}{
		{
			"falla bloqueada",
			domain.OpsEvent{Kind: domain.OpsUnitFailing, Unit: "zonaprop/palermo", Failures: 3, Status: domain.JobBlocked, Error: long, NextRunAt: &next},
			[]string{"zonaprop/palermo lleva 3 fallas seguidas (bloqueada por el anti-bot)", "Último error: ", "Próximo intento: " + next.Local().Format("02/01 15:04")},
			[]string{"segunda línea"},
		},
		{
			"falla sin error ni próximo intento",
			domain.OpsEvent{Kind: domain.OpsUnitFailing, Unit: "u", Failures: 2, Status: domain.JobFailed},
			[]string{"(con error)", "Próximo intento: –"},
			[]string{"Último error"},
		},
		{
			"otro estado",
			domain.OpsEvent{Kind: domain.OpsUnitFailing, Unit: "u", Failures: 2, Status: "rara"},
			[]string{"(rara)"},
			nil,
		},
		{"recuperada", domain.OpsEvent{Kind: domain.OpsUnitRecovered, Unit: "u"}, []string{"✅", "la unidad u volvió a andar"}, nil},
		{"sin backups", domain.OpsEvent{Kind: domain.OpsBackupStale, MaxAge: "26h"}, []string{"no hay ningún backup", "cada 26h", "servicio backup"}, nil},
		{"backup viejo", domain.OpsEvent{Kind: domain.OpsBackupStale, MaxAge: "26h", LastBackupAt: &next}, []string{"el último backup de la base es del", "(más de 26h)"}, nil},
		{"backup nuevo", domain.OpsEvent{Kind: domain.OpsBackupRecovered, LastBackupAt: &next}, []string{"hay un backup nuevo"}, nil},
		{"página caída", domain.OpsEvent{Kind: domain.OpsPageFailing, Page: "/estadisticas", Failures: 2, Error: "HTTP 500"}, []string{"la página /estadisticas falló 2 revisiones seguidas (HTTP 500)", "hasta que se recupere"}, nil},
		{"página recuperada", domain.OpsEvent{Kind: domain.OpsPageRecovered, Page: "/estadisticas"}, []string{"la página /estadisticas volvió a responder"}, nil},
		{"prueba", domain.OpsEvent{Kind: domain.OpsTest}, []string{"prueba de alertas"}, nil},
		{"desconocido", domain.OpsEvent{Kind: "otra_cosa"}, []string{"Portero · otra_cosa"}, nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := OpsText(c.e)
			for _, w := range c.want {
				if !strings.Contains(got, w) {
					t.Errorf("falta %q en %q", w, got)
				}
			}
			for _, w := range c.not {
				if strings.Contains(got, w) {
					t.Errorf("no debería estar %q en %q", w, got)
				}
			}
		})
	}
}

func TestNotifyOpsChannels(t *testing.T) {
	ctx := context.Background()
	e := domain.OpsEvent{Kind: domain.OpsTest, At: time.Date(2026, 11, 2, 10, 0, 0, 0, time.UTC)}

	var buf bytes.Buffer
	if err := NewWriter(&buf, 0).NotifyOps(ctx, e); err != nil || !strings.Contains(buf.String(), "prueba de alertas") {
		t.Errorf("writer: %q %v", buf.String(), err)
	}

	srv, c := capture(t, 200, `{"ok":true,"result":{}}`)
	tg, _ := NewTelegram(TelegramOptions{Token: "1:A", ChatID: "9", APIURL: srv.URL + "/"})
	if err := tg.NotifyOps(ctx, e); err != nil || !strings.Contains(string(c.body), "prueba de alertas") {
		t.Errorf("telegram: %s %v", c.body, err)
	}

	srv, c = capture(t, 200, "ok")
	sl, _ := NewSlack(SlackOptions{WebhookURL: srv.URL})
	if err := sl.NotifyOps(ctx, e); err != nil || !strings.Contains(string(c.body), "prueba de alertas") {
		t.Errorf("slack: %s %v", c.body, err)
	}

	srv, c = capture(t, 204, "")
	wh, _ := NewWebhook(WebhookOptions{URL: srv.URL, Secret: "s"})
	if err := wh.NotifyOps(ctx, e); err != nil {
		t.Fatal(err)
	}
	var p OpsPayload
	if err := json.Unmarshal(c.body, &p); err != nil || p.Ops.Kind != domain.OpsTest || !strings.Contains(p.Text, "prueba") {
		t.Errorf("webhook: %+v %v", p, err)
	}
	if c.sig != Sign("s", c.body) {
		t.Errorf("webhook sin firma: %q", c.sig)
	}
}
