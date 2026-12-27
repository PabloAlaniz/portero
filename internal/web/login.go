package web

import (
	"errors"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/pabloalaniz/portero/internal/usecase"
)

// --- login -------------------------------------------------------------------

func (s *Server) loginPage(w http.ResponseWriter, r *http.Request) {
	if _, ok := currentSession(r); ok {
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}
	s.render(w, r, http.StatusOK, "login", "Ingresar", map[string]any{"Next": safeNext(r.URL.Query().Get("next"))})
}

// safeNext evita redirecciones abiertas: solo rutas locales. Los navegadores
// descartan tabs y saltos de línea al leer una URL y tratan "\\" como "/",
// así que "/\t/sitio" o "/\\sitio" terminan en "//sitio" (otro host): se
// rechaza cualquier carácter de control o barra invertida.
func safeNext(next string) string {
	if !strings.HasPrefix(next, "/") || strings.HasPrefix(next, "//") {
		return "/"
	}
	for _, c := range next {
		if c < 0x20 || c == 0x7f || c == '\\' {
			return "/"
		}
	}
	if u, err := url.Parse(next); err != nil || u.Scheme != "" || u.Host != "" {
		return "/"
	}
	return next
}

func (s *Server) loginSubmit(w http.ResponseWriter, r *http.Request) {
	ip, now := s.clientIP(r), s.d.Clock.Now()
	next := safeNext(r.PostFormValue("next"))
	email := r.PostFormValue("email")
	data := map[string]any{"Next": next, "Email": email}
	if s.limiter.blocked(ip, now) {
		data["Error"] = "Demasiados intentos fallidos. Esperá unos minutos."
		s.render(w, r, http.StatusTooManyRequests, "login", "Ingresar", data)
		return
	}
	token, sess, _, err := s.d.Auth.Login(r.Context(), email, r.PostFormValue("password"), r.UserAgent())
	if errors.Is(err, usecase.ErrBadCredentials) {
		s.limiter.fail(ip, now)
		data["Error"] = "Email o contraseña incorrectos."
		s.render(w, r, http.StatusUnauthorized, "login", "Ingresar", data)
		return
	}
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	s.limiter.reset(ip)
	setSessionCookie(w, r, token, sess.ExpiresAt)
	http.Redirect(w, r, next, http.StatusSeeOther) //nolint:gosec // G710: next pasó por safeNext (solo rutas locales)
}

// setSessionCookie deja la cookie de sesión. Secure solo por HTTPS: en
// desarrollo local por HTTP la cookie no llegaría nunca. Detrás de un proxy
// TLS se detecta por X-Forwarded-Proto.
func setSessionCookie(w http.ResponseWriter, r *http.Request, token string, expires time.Time) {
	http.SetCookie(w, &http.Cookie{ //nolint:gosec // G124: Secure según el esquema del pedido (ver arriba)
		Name: SessionCookie, Value: token, Path: "/", Expires: expires,
		HttpOnly: true, Secure: secureRequest(r), SameSite: http.SameSiteLaxMode,
	})
}

func (s *Server) logout(w http.ResponseWriter, r *http.Request) {
	if si, ok := currentSession(r); ok {
		if err := s.d.Auth.Logout(r.Context(), si.token); err != nil {
			s.serverError(w, r, err)
			return
		}
	}
	http.SetCookie(w, &http.Cookie{ //nolint:gosec // G124: igual que en el login
		Name: SessionCookie, Value: "", Path: "/", MaxAge: -1,
		HttpOnly: true, Secure: secureRequest(r), SameSite: http.SameSiteLaxMode,
	})
	http.Redirect(w, r, "/login", http.StatusSeeOther)
}
