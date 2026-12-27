package web

import (
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/pabloalaniz/portero/internal/domain"
	"github.com/pabloalaniz/portero/internal/ports"
	"github.com/pabloalaniz/portero/internal/usecase"
)

// --- registro ---------------------------------------------------------------

func (s *Server) signupPage(w http.ResponseWriter, r *http.Request) {
	if _, ok := currentSession(r); ok {
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}
	s.render(w, r, http.StatusOK, "signup", "Crear cuenta", map[string]any{
		"Next": safeNext(r.URL.Query().Get("next")), "MinPassword": domain.MinPasswordLen,
	})
}

func (s *Server) signupSubmit(w http.ResponseWriter, r *http.Request) {
	ip, now := s.clientIP(r), s.d.Clock.Now()
	email, name := strings.TrimSpace(r.PostFormValue("email")), strings.TrimSpace(r.PostFormValue("name"))
	next := safeNext(r.PostFormValue("next"))
	data := map[string]any{"Next": next, "Email": email, "Name": name, "MinPassword": domain.MinPasswordLen}
	fail := func(status int, msg string) {
		data["Error"] = msg
		s.render(w, r, status, "signup", "Crear cuenta", data)
	}
	// Cada intento cuenta (exitoso o no): límite de altas por IP.
	if s.signups.blocked(ip, now) {
		fail(http.StatusTooManyRequests, "Demasiadas cuentas creadas desde esta conexión. Probá en un rato.")
		return
	}
	s.signups.fail(ip, now)
	if len([]rune(name)) > 80 {
		fail(http.StatusUnprocessableEntity, "El nombre es demasiado largo.")
		return
	}
	pw := r.PostFormValue("password")
	if pw != r.PostFormValue("password2") {
		fail(http.StatusUnprocessableEntity, "Las contraseñas no coinciden.")
		return
	}
	_, err := s.d.Auth.CreateUser(r.Context(), email, name, pw, domain.RoleUser)
	switch {
	case errors.Is(err, ports.ErrConflict):
		// Mismo mensaje que cualquier otra falla: no confirma qué emails tienen cuenta.
		fail(http.StatusUnprocessableEntity, "No se pudo crear la cuenta con ese email. Si ya tenés una, ingresá.")
		return
	case errors.Is(err, domain.ErrInvalidUser):
		fail(http.StatusUnprocessableEntity, strings.TrimPrefix(err.Error(), domain.ErrInvalidUser.Error()+": "))
		return
	case err != nil:
		s.serverError(w, r, err)
		return
	}
	token, sess, _, err := s.d.Auth.Login(r.Context(), email, pw, r.UserAgent())
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	setSessionCookie(w, r, token, sess.ExpiresAt)
	http.Redirect(w, r, next, http.StatusSeeOther) //nolint:gosec // G710: next pasó por safeNext
}

// --- favoritos --------------------------------------------------------------

func (s *Server) favoritesPage(w http.ResponseWriter, r *http.Request) {
	s.renderFavorites(w, r, http.StatusOK, "")
}

func (s *Server) renderFavorites(w http.ResponseWriter, r *http.Request, status int, errMsg string) {
	si, _ := currentSession(r)
	lists, err := s.d.Favorites.Lists(r.Context(), si.user.ID)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	s.render(w, r, status, "favorites", "Favoritos", map[string]any{"Lists": lists, "Error": errMsg})
}

// favoritesCreate crea una lista; con ?aviso= guarda además ese aviso y
// vuelve a su ficha.
func (s *Server) favoritesCreate(w http.ResponseWriter, r *http.Request) {
	si, _ := currentSession(r)
	l, err := s.d.Favorites.Create(r.Context(), si.user.ID, r.PostFormValue("name"))
	if errors.Is(err, domain.ErrInvalidFilter) || errors.Is(err, ports.ErrConflict) {
		s.renderFavorites(w, r, http.StatusUnprocessableEntity, err.Error())
		return
	}
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	if id := r.PostFormValue("aviso"); id != "" {
		if err := s.d.Favorites.Add(r.Context(), si.user.ID, l.ID, id); err != nil && !errors.Is(err, usecase.ErrNotFound) {
			s.serverError(w, r, err)
			return
		}
		http.Redirect(w, r, listingPath(id)+"#listas", http.StatusSeeOther) //nolint:gosec // G710: listingPath arma una ruta local /listings/... con cada parte escapada
		return
	}
	http.Redirect(w, r, "/favoritos/"+strconv.FormatInt(l.ID, 10), http.StatusSeeOther)
}

// starData es el botón de favorito de una fila.
type starData struct {
	ID       string
	On       bool
	LoggedIn bool
}

// favoriteToggle agrega o quita un aviso (?aviso=, ?lista= opcional: por
// defecto la primera lista). Con htmx devuelve el botón; si no, vuelve a la
// página anterior.
func (s *Server) favoriteToggle(w http.ResponseWriter, r *http.Request) {
	si, _ := currentSession(r)
	id := r.FormValue("aviso")
	var listID int64
	if v := r.FormValue("lista"); v != "" {
		n, err := strconv.ParseInt(v, 10, 64)
		if err != nil {
			s.renderError(w, r, http.StatusNotFound, "No existe esa lista.")
			return
		}
		listID = n
	}
	on, err := s.d.Favorites.Toggle(r.Context(), si.user.ID, listID, id)
	if errors.Is(err, usecase.ErrNotFound) {
		s.renderError(w, r, http.StatusNotFound, "No existe esa lista o ese aviso.")
		return
	}
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	if isHX(r) && listID == 0 {
		// La estrella de la tabla refleja "está en alguna lista".
		in, err := s.d.Favorites.Marked(r.Context(), si.user.ID, []string{id})
		if err != nil {
			s.serverError(w, r, err)
			return
		}
		s.renderBlock(w, r, http.StatusOK, "explore", "star-block", "", starData{ID: id, On: on || len(in[id]) > 0, LoggedIn: true})
		return
	}
	http.Redirect(w, r, localPath(r.Referer(), listingPath(id)), http.StatusSeeOther) //nolint:gosec // G710: localPath solo devuelve rutas locales
}

func (s *Server) favoriteListID(w http.ResponseWriter, r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		s.renderError(w, r, http.StatusNotFound, "No existe esa lista.")
		return 0, false
	}
	return id, true
}

func (s *Server) favoriteListPage(w http.ResponseWriter, r *http.Request) {
	si, _ := currentSession(r)
	id, ok := s.favoriteListID(w, r)
	if !ok {
		return
	}
	l, items, err := s.d.Favorites.Get(r.Context(), si.user.ID, id)
	if errors.Is(err, usecase.ErrNotFound) {
		s.renderError(w, r, http.StatusNotFound, "No existe esa lista.")
		return
	}
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	var drops, rises, delisted int
	for _, it := range items {
		switch c := it.ChangeSinceAdded(); {
		case c < 0:
			drops++
		case c > 0:
			rises++
		}
		if it.DelistedAt != nil {
			delisted++
		}
	}
	s.render(w, r, http.StatusOK, "favlist", l.Name, map[string]any{
		"List": l, "Items": items, "Drops": drops, "Rises": rises, "Delisted": delisted, "Error": r.URL.Query().Get("error"),
	})
}

func (s *Server) favoriteListRename(w http.ResponseWriter, r *http.Request) {
	si, _ := currentSession(r)
	id, ok := s.favoriteListID(w, r)
	if !ok {
		return
	}
	err := s.d.Favorites.Rename(r.Context(), si.user.ID, id, r.PostFormValue("name"))
	to := "/favoritos/" + strconv.FormatInt(id, 10)
	switch {
	case errors.Is(err, usecase.ErrNotFound):
		s.renderError(w, r, http.StatusNotFound, "No existe esa lista.")
		return
	case errors.Is(err, domain.ErrInvalidFilter), errors.Is(err, ports.ErrConflict):
		to += "?error=" + url.QueryEscape(err.Error())
	case err != nil:
		s.serverError(w, r, err)
		return
	}
	http.Redirect(w, r, to, http.StatusSeeOther)
}

func (s *Server) favoriteListDelete(w http.ResponseWriter, r *http.Request) {
	si, _ := currentSession(r)
	id, ok := s.favoriteListID(w, r)
	if !ok {
		return
	}
	if err := s.d.Favorites.Delete(r.Context(), si.user.ID, id); err != nil && !errors.Is(err, usecase.ErrNotFound) {
		s.serverError(w, r, err)
		return
	}
	http.Redirect(w, r, "/favoritos", http.StatusSeeOther)
}

func (s *Server) favoriteRemove(w http.ResponseWriter, r *http.Request) {
	si, _ := currentSession(r)
	id, ok := s.favoriteListID(w, r)
	if !ok {
		return
	}
	if err := s.d.Favorites.Remove(r.Context(), si.user.ID, id, r.FormValue("aviso")); err != nil {
		s.serverError(w, r, err)
		return
	}
	http.Redirect(w, r, "/favoritos/"+strconv.FormatInt(id, 10), http.StatusSeeOther)
}
