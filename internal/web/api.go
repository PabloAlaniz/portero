package web

import (
	"compress/gzip"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/pabloalaniz/portero/internal/domain"
)

// API de aportes: la usa la CLI (y la web local) de quien eligió compartir
// sus búsquedas. Se autentica con una clave de aportante en
// "Authorization: Bearer ptc_..."; no usa cookies ni sesión.

const (
	// maxContributionBody es el tope del cuerpo comprimido.
	maxContributionBody = 64 << 20
	// maxContributionRaw es el tope una vez descomprimido.
	maxContributionRaw = 400 << 20
	// maxConcurrentContributions es cuántos aportes se validan a la vez; el
	// resto recibe 503 y la CLI los reintenta más tarde.
	maxConcurrentContributions = 2
)

func (s *Server) apiRoutes() {
	if s.d.Contributions == nil {
		return
	}
	s.mux.HandleFunc("POST /api/v1/contributors", s.apiRegisterContributor)
	s.mux.HandleFunc("GET /api/v1/contributors/me", s.apiContributorMe)
	s.mux.HandleFunc("POST /api/v1/contributions", s.apiContribute)
}

type apiError struct {
	Error string `json:"error"`
}

func writeAPI(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func (s *Server) apiRegisterContributor(w http.ResponseWriter, r *http.Request) {
	ip, now := s.clientIP(r), s.d.Clock.Now()
	if s.contribSignups.blocked(ip, now) {
		writeAPI(w, http.StatusTooManyRequests, apiError{"demasiadas claves nuevas desde esta IP; probá más tarde"})
		return
	}
	s.contribSignups.fail(ip, now)
	key, c, err := s.d.Contributions.Register(r.Context())
	if err != nil {
		s.apiServerError(w, r, err)
		return
	}
	writeAPI(w, http.StatusCreated, struct {
		Key         string             `json:"key"`
		Contributor domain.Contributor `json:"contributor"`
	}{key, c})
}

func (s *Server) apiContributor(w http.ResponseWriter, r *http.Request) (domain.Contributor, bool) {
	key, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !ok {
		writeAPI(w, http.StatusUnauthorized, apiError{"falta la clave de aportante (Authorization: Bearer ...)"})
		return domain.Contributor{}, false
	}
	c, err := s.d.Contributions.Authenticate(r.Context(), strings.TrimSpace(key))
	if errors.Is(err, domain.ErrContributorUnknown) {
		writeAPI(w, http.StatusUnauthorized, apiError{err.Error()})
		return c, false
	}
	if err != nil {
		s.apiServerError(w, r, err)
		return c, false
	}
	return c, true
}

func (s *Server) apiContributorMe(w http.ResponseWriter, r *http.Request) {
	if c, ok := s.apiContributor(w, r); ok {
		writeAPI(w, http.StatusOK, c)
	}
}

func (s *Server) apiContribute(w http.ResponseWriter, r *http.Request) {
	c, ok := s.apiContributor(w, r)
	if !ok {
		return
	}
	select {
	case s.contribIngest <- struct{}{}:
		defer func() { <-s.contribIngest }()
	default:
		w.Header().Set("Retry-After", "60")
		writeAPI(w, http.StatusServiceUnavailable, apiError{"el servidor está procesando otros aportes; se reintenta solo más tarde"})
		return
	}
	id, now := contributorLimitKey(c), s.d.Clock.Now()
	if s.contribUploads.blocked(id, now) {
		writeAPI(w, http.StatusTooManyRequests, apiError{"demasiados aportes en la última hora; se reintentan solos más tarde"})
		return
	}
	s.contribUploads.fail(id, now)
	// Un aporte grande tarda más que los timeouts generales del servidor.
	rc := http.NewResponseController(w)
	_ = rc.SetReadDeadline(time.Now().Add(5 * time.Minute))
	_ = rc.SetWriteDeadline(time.Now().Add(6 * time.Minute))
	var body io.Reader = http.MaxBytesReader(w, r.Body, maxContributionBody)
	if strings.EqualFold(r.Header.Get("Content-Encoding"), "gzip") {
		zr, err := gzip.NewReader(body)
		if err != nil {
			writeAPI(w, http.StatusBadRequest, apiError{"cuerpo gzip inválido"})
			return
		}
		defer zr.Close()
		body = zr
	}
	receipt, err := s.d.Contributions.Ingest(r.Context(), c, io.LimitReader(body, maxContributionRaw))
	var tooBig *http.MaxBytesError
	switch {
	case errors.As(err, &tooBig):
		writeAPI(w, http.StatusRequestEntityTooLarge, apiError{"aporte demasiado grande"})
	case errors.Is(err, domain.ErrContributionInvalid):
		writeAPI(w, http.StatusBadRequest, apiError{err.Error()})
	case errors.Is(err, domain.ErrContributionUnverified):
		s.d.Logger.Warn("aporte sin verificar: no se pudo leer ninguna ficha del sitio", "aportante", c.ID)
		w.Header().Set("Retry-After", "900")
		writeAPI(w, http.StatusServiceUnavailable, apiError{err.Error()})
	case err != nil:
		s.apiServerError(w, r, err)
	default:
		s.d.Logger.Info("aporte recibido", "id", receipt.ID, "aportante", c.ID, "estado", receipt.Status,
			"avisos", receipt.Listings, "verificados", receipt.Checked, "distintos", receipt.Mismatched)
		writeAPI(w, http.StatusOK, receipt)
	}
}

func (s *Server) apiServerError(w http.ResponseWriter, r *http.Request, err error) {
	s.d.Logger.Error("api", "path", r.URL.Path, "error", err)
	writeAPI(w, http.StatusInternalServerError, apiError{"error interno"})
}

func contributorLimitKey(c domain.Contributor) string {
	return "contributor:" + strconv.FormatInt(c.ID, 10)
}
