// Package notifier implementa ports.Notifier: stdout, webhook genérico (JSON),
// Telegram (Bot API) y Slack (incoming webhook).
//
// Los canales HTTP nunca incluyen la URL en los errores: en Telegram y Slack
// la URL lleva el secreto (token o webhook).
package notifier

import (
	"fmt"
	"strings"

	"github.com/pabloalaniz/portero/internal/domain"
)

// DefaultMaxItems es cuántos avisos se listan por sección en los mensajes de
// texto; el resto se resume en "y N más".
const DefaultMaxItems = 10

// Text arma el mensaje de texto plano de una alerta.
func Text(a domain.Alert, maxItems int) string {
	if maxItems <= 0 {
		maxItems = DefaultMaxItems
	}
	var b strings.Builder
	c := a.Changes
	fmt.Fprintf(&b, "Portero · %s: %s\n", a.Search, countLine(c))
	if a.SearchURL != "" {
		b.WriteString(a.SearchURL + "\n")
	}
	section := func(title string, n int, line func(i int) string) {
		if n == 0 {
			return
		}
		fmt.Fprintf(&b, "\n%s (%d)\n", title, n)
		for i := range min(n, maxItems) {
			b.WriteString("• " + line(i) + "\n")
		}
		if n > maxItems {
			fmt.Fprintf(&b, "  y %d más\n", n-maxItems)
		}
	}
	section("Nuevos", len(c.New), func(i int) string { return refLine(c.New[i]) })
	section("Cambios de precio", len(c.PriceChanges), func(i int) string {
		p := c.PriceChanges[i]
		kind := ""
		if p.Kind == "expenses" {
			kind = " expensas"
		}
		return fmt.Sprintf("%s → %s (%+.1f%%%s) %s\n  %s", Money(p.Previous, p.Currency), Money(p.Current, p.Currency),
			p.Pct(), kind, oneLine(p.Title, 70), p.URL)
	})
	section("Dados de baja", len(c.Delisted), func(i int) string { return refLine(c.Delisted[i]) })
	return strings.TrimRight(b.String(), "\n")
}

func countLine(c domain.Changes) string {
	var parts []string
	add := func(n int, one, many string) {
		switch {
		case n == 1:
			parts = append(parts, "1 "+one)
		case n > 1:
			parts = append(parts, fmt.Sprintf("%d %s", n, many))
		}
	}
	add(len(c.New), "nuevo", "nuevos")
	add(len(c.PriceChanges), "cambio de precio", "cambios de precio")
	add(len(c.Delisted), "baja", "bajas")
	if len(parts) == 0 {
		return "sin cambios"
	}
	return strings.Join(parts, ", ")
}

func refLine(r domain.ListingSummary) string {
	where := ""
	if r.Neighborhood != "" {
		where = " · " + r.Neighborhood
	}
	return fmt.Sprintf("%s%s · %s\n  %s", Money(r.Price, r.Currency), where, oneLine(r.Title, 70), r.URL)
}

func oneLine(s string, n int) string {
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > n {
		return string(r[:n-1]) + "…"
	}
	return s
}

// Money formatea un monto con separador de miles ("USD 120.000").
func Money(v float64, c domain.Currency) string { return domain.FormatMoney(v, c) }

// truncateRunes corta s a n runas (límites de largo de Telegram/Slack).
func truncateRunes(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n-1]) + "…"
	}
	return s
}
