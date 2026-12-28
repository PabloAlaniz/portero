package web

import (
	"errors"
	"net/http"
	"net/url"
	"strings"

	"github.com/pabloalaniz/portero/internal/domain"
	"github.com/pabloalaniz/portero/internal/ports"
	"github.com/pabloalaniz/portero/internal/usecase"
)

// --- administración -----------------------------------------------------------

func (s *Server) adminCoverage(w http.ResponseWriter, r *http.Request) {
	units, err := s.d.Coverage.Units(r.Context())
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	var active, paused, partial, listings int
	for _, u := range units {
		switch {
		case !u.Enabled:
			paused++
		default:
			active++
		}
		if u.OpenRunID != 0 {
			partial++
		}
		listings += u.LastCompleteListings
	}
	data := map[string]any{
		"Units": units, "Active": active, "Paused": paused, "Partial": partial, "Listings": listings,
		"Flash": r.URL.Query().Get("ok"),
	}
	s.render(w, r, http.StatusOK, "coverage", "Cobertura", data)
}

func (s *Server) adminCoverageRun(w http.ResponseWriter, r *http.Request) {
	si, _ := currentSession(r)
	key := r.PathValue("key")
	_, ok, err := s.d.Jobs.Enqueue(r.Context(), key, si.user.Email, s.d.Clock.Now())
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	msg := "encolada"
	if !ok {
		msg = "ya-en-cola"
	}
	http.Redirect(w, r, "/admin/coverage?ok="+msg+"#"+url.QueryEscape(key), http.StatusSeeOther)
}

func (s *Server) adminCoverageEnable(enabled bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if err := s.d.Coverage.SetEnabled(r.Context(), r.PathValue("key"), enabled); err != nil {
			s.renderError(w, r, http.StatusNotFound, err.Error())
			return
		}
		http.Redirect(w, r, "/admin/coverage#"+url.QueryEscape(r.PathValue("key")), http.StatusSeeOther)
	}
}

func (s *Server) adminJobs(w http.ResponseWriter, r *http.Request) {
	jobs, err := s.d.Jobs.Jobs(r.Context(), 100)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	var queued, running int
	for _, j := range jobs {
		switch j.Status {
		case domain.JobQueued:
			queued++
		case domain.JobRunning:
			running++
		}
	}
	data := map[string]any{"Jobs": jobs, "Queued": queued, "Running": running, "Now": s.d.Clock.Now()}
	if isHX(r) {
		s.renderBlock(w, r, http.StatusOK, "jobs", "jobs-table", "", data)
		return
	}
	s.render(w, r, http.StatusOK, "jobs", "Jobs", data)
}

func (s *Server) adminUsers(w http.ResponseWriter, r *http.Request) {
	s.renderUsers(w, r, http.StatusOK, "", r.URL.Query().Get("ok"))
}

func (s *Server) renderUsers(w http.ResponseWriter, r *http.Request, status int, errMsg, flash string) {
	users, err := s.d.Auth.Users(r.Context())
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	s.render(w, r, status, "users", "Usuarios", map[string]any{
		"Users": users, "Error": errMsg, "Flash": flash, "MinPassword": domain.MinPasswordLen,
	})
}

func (s *Server) adminUserCreate(w http.ResponseWriter, r *http.Request) {
	role, err := domain.ParseRole(r.PostFormValue("role"))
	if err == nil {
		_, err = s.d.Auth.CreateUser(r.Context(), r.PostFormValue("email"), strings.TrimSpace(r.PostFormValue("name")),
			r.PostFormValue("password"), role)
	}
	switch {
	case err == nil:
		http.Redirect(w, r, "/admin/users?ok=creado", http.StatusSeeOther)
	case errors.Is(err, domain.ErrInvalidUser), errors.Is(err, ports.ErrConflict):
		s.renderUsers(w, r, http.StatusUnprocessableEntity, err.Error(), "")
	default:
		s.serverError(w, r, err)
	}
}

func (s *Server) adminUserStatus(w http.ResponseWriter, r *http.Request) {
	si, _ := currentSession(r)
	email := r.PostFormValue("email")
	disable := r.PostFormValue("action") == "disable"
	if disable && strings.EqualFold(email, si.user.Email) {
		s.renderUsers(w, r, http.StatusUnprocessableEntity, "No podés desactivar tu propio usuario.", "")
		return
	}
	if err := s.d.Auth.SetDisabled(r.Context(), email, disable); err != nil {
		if errors.Is(err, usecase.ErrNotFound) || errors.Is(err, domain.ErrInvalidUser) {
			s.renderUsers(w, r, http.StatusUnprocessableEntity, err.Error(), "")
			return
		}
		s.serverError(w, r, err)
		return
	}
	http.Redirect(w, r, "/admin/users?ok=actualizado", http.StatusSeeOther)
}

// listingKey arma la clave del aviso ("fuente/id", ver domain.ListingRef)
