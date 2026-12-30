// Package fxrate consulta la cotización del dólar oficial.
package fxrate

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/pabloalaniz/portero/internal/domain"
	"github.com/pabloalaniz/portero/internal/ports"
)

// BCRAURL es la API pública de estadísticas cambiarias del Banco Central:
// las cotizaciones del último día publicado.
const BCRAURL = "https://api.bcra.gob.ar/estadisticascambiarias/v1.0/Cotizaciones"

const (
	timeout = 20 * time.Second
	maxBody = 1 << 20
)

// BCRA implementa ports.ExchangeRateSource con la API del Banco Central.
type BCRA struct {
	url    string
	client *http.Client
}

var _ ports.ExchangeRateSource = (*BCRA)(nil)

// NewBCRA construye el cliente (url vacía = BCRAURL).
func NewBCRA(url string) *BCRA {
	if url == "" {
		url = BCRAURL
	}
	return &BCRA{url: url, client: &http.Client{Timeout: timeout}}
}

// OfficialRate implementa ports.ExchangeRateSource.
func (b *BCRA) OfficialRate(ctx context.Context) (domain.ExchangeRate, error) {
	var out domain.ExchangeRate
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, b.url, http.NoBody)
	if err != nil {
		return out, err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "portero")
	resp, err := b.client.Do(req)
	if err != nil {
		return out, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return out, fmt.Errorf("BCRA respondió %d", resp.StatusCode)
	}
	var body struct {
		Results struct {
			Day   string `json:"fecha"`
			Rates []struct {
				Code string  `json:"codigoMoneda"`
				Rate float64 `json:"tipoCotizacion"`
			} `json:"detalle"`
		} `json:"results"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxBody)).Decode(&body); err != nil {
		return out, fmt.Errorf("leyendo la respuesta del BCRA: %w", err)
	}
	day, err := time.Parse(time.DateOnly, body.Results.Day)
	if err != nil {
		return out, fmt.Errorf("fecha del BCRA: %w", err)
	}
	for _, r := range body.Results.Rates {
		if r.Code == "USD" && r.Rate > 0 {
			return domain.ExchangeRate{ARSPerUSD: r.Rate, Day: day, Source: "BCRA"}, nil
		}
	}
	return out, errors.New("la respuesta del BCRA no trae el dólar")
}
