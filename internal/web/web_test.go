package web_test

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/pabloalaniz/portero/internal/adapters/passwords"
	"github.com/pabloalaniz/portero/internal/adapters/store/pgstore"
	"github.com/pabloalaniz/portero/internal/adapters/timing"
	"github.com/pabloalaniz/portero/internal/domain"
	"github.com/pabloalaniz/portero/internal/testutil/pgtest"
	"github.com/pabloalaniz/portero/internal/usecase"
	"github.com/pabloalaniz/portero/internal/web"
)

const testPassword = "clave-de-test-123"

type env struct {
	t    *testing.T
	db   *pgstore.DB
	srv  *httptest.Server
	auth *usecase.Auth
	web  *web.Server
}

func newEnv(t *testing.T, opts ...func(*web.Deps)) *env {
	t.Helper()
	ctx := context.Background()
	db, err := pgstore.Connect(ctx, pgtest.DSN(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(db.Close)
	auth, err := usecase.NewAuth(db, db, passwords.Bcrypt{Cost: 4}, timing.System{})
	if err != nil {
		t.Fatal(err)
	}
	deps := web.Deps{
		Auth: auth, Searches: usecase.NewSavedSearches(db, timing.System{}),
		Favorites: usecase.NewFavorites(db, timing.System{}),
		Listings:  db, Rates: db, Coverage: db, Jobs: db, Health: db.Ping, Clock: timing.System{},
	}
	for _, o := range opts {
		o(&deps)
	}
	w, err := web.New(deps)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(w.Handler())
	t.Cleanup(srv.Close)
	for _, u := range []struct {
		email string
		role  domain.Role
	}{{"admin@x.com", domain.RoleAdmin}, {"ana@x.com", domain.RoleUser}, {"beto@x.com", domain.RoleUser}} {
		if _, err := auth.CreateUser(ctx, u.email, "", testPassword, u.role); err != nil {
			t.Fatal(err)
		}
	}
	// Avisos de Retiro: uno con fórmula en el título (CSV) y uno dado de baja.
	st := db.Exporter(domain.OperationSale)
	area := 50.0
	rooms := 2
	mk := func(id, title string, price float64) domain.Listing {
		return domain.Listing{
			Source: "zonaprop",
			ID:     id, URL: "https://www.portal.test/propiedades/x-" + id + ".html", Title: title,
			PropertyType: "Departamentos", PostingType: "PROPERTY",
			Prices:   []domain.Price{{Amount: price, Currency: domain.CurrencyUSD, Operation: domain.OperationSale}},
			Features: domain.Features{TotalAreaM2: &area, Rooms: &rooms},
			Location: domain.Location{Neighborhood: "Retiro", City: "Capital Federal", Address: "Esmeralda 900"},
		}
	}
	if err := st.Write(ctx, mk("10000001", "Depto luminoso", 100_000), mk("10000002", "=HYPERLINK(\"x\")", 150_000)); err != nil {
		t.Fatal(err)
	}
	return &env{t: t, db: db, srv: srv, auth: auth, web: w}
}

// client es un navegador con cookies que manda los headers que mandaría
// un navegador real en pedidos del mismo sitio.
type client struct {
	e    *env
	http *http.Client
	csrf string
}

func (e *env) client() *client {
	jar, _ := cookiejar.New(nil)
	return &client{e: e, http: &http.Client{Jar: jar, CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}}}
}

func (c *client) do(method, path string, form url.Values, hdr map[string]string) (int, string, http.Header) {
	c.e.t.Helper()
	var body io.Reader
	if form != nil {
		body = strings.NewReader(form.Encode())
	}
	req, _ := http.NewRequest(method, c.e.srv.URL+path, body)
	if form != nil {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	req.Header.Set("Sec-Fetch-Site", "same-origin")
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	res, err := c.http.Do(req)
	if err != nil {
		c.e.t.Fatal(err)
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	if m := csrfRe.FindSubmatch(b); m != nil {
		c.csrf = string(m[1])
	}
	return res.StatusCode, string(b), res.Header
}

var csrfRe = regexp.MustCompile(`name="_csrf" value="([^"]+)"`)

func (c *client) login(email string) {
	c.e.t.Helper()
	code, _, h := c.do("POST", "/login", url.Values{"email": {email}, "password": {testPassword}, "next": {"/"}}, nil)
	if code != http.StatusSeeOther || h.Get("Location") != "/" {
		c.e.t.Fatalf("login %s: %d %s", email, code, h.Get("Location"))
	}
	c.do("GET", "/", nil, nil) // carga el token CSRF
}

func (c *client) post(path string, form url.Values) (int, string, http.Header) {
	if form == nil {
		form = url.Values{}
	}
	form.Set("_csrf", c.csrf)
	return c.do("POST", path, form, nil)
}

func TestLoginAndAccessControl(t *testing.T) {
	e := newEnv(t)
	c := e.client()

	if code, _, h := c.do("GET", "/mis-busquedas", nil, nil); code != http.StatusSeeOther || !strings.HasPrefix(h.Get("Location"), "/login?next=") {
		t.Fatalf("sin sesión: %d %s", code, h.Get("Location"))
	}
	if code, body, _ := c.do("POST", "/login", url.Values{"email": {"ana@x.com"}, "password": {"mala-mala-mala"}}, nil); code != http.StatusUnauthorized || !strings.Contains(body, "incorrectos") {
		t.Fatalf("contraseña mala: %d", code)
	}
	// Un email inexistente da el mismo error (no revela cuentas).
	if code, _, _ := c.do("POST", "/login", url.Values{"email": {"nadie@x.com"}, "password": {testPassword}}, nil); code != http.StatusUnauthorized {
		t.Fatalf("email inexistente: %d", code)
	}
	// Login desde otro sitio.
	if code, _, _ := c.do("POST", "/login", url.Values{"email": {"ana@x.com"}, "password": {testPassword}}, map[string]string{"Sec-Fetch-Site": "cross-site"}); code != http.StatusForbidden {
		t.Fatalf("login cross-site: %d", code)
	}
	// Redirección abierta: next externo vuelve a /.
	code, _, h := c.do("POST", "/login", url.Values{"email": {"ana@x.com"}, "password": {testPassword}, "next": {"//evil.com/x"}}, nil)
	if code != http.StatusSeeOther || h.Get("Location") != "/" {
		t.Fatalf("next externo: %d %s", code, h.Get("Location"))
	}
	c.do("GET", "/", nil, nil)

	// Usuario común: no entra a administración.
	for _, p := range []string{"/admin/coverage", "/admin/jobs", "/admin/users"} {
		if code, _, _ := c.do("GET", p, nil, nil); code != http.StatusForbidden {
			t.Errorf("%s como usuario: %d", p, code)
		}
	}
	// POST sin token CSRF.
	if code, _, _ := c.do("POST", "/searches", url.Values{"name": {"x"}, "op": {"venta"}}, nil); code != http.StatusForbidden {
		t.Errorf("POST sin CSRF: %d", code)
	}
	// Logout invalida la sesión en el servidor.
	if code, _, _ := c.post("/logout", nil); code != http.StatusSeeOther {
		t.Fatalf("logout: %d", code)
	}
	if code, _, _ := c.do("GET", "/mis-busquedas", nil, nil); code != http.StatusSeeOther {
		t.Errorf("después del logout: %d", code)
	}
}

func TestLoginRateLimit(t *testing.T) {
	e := newEnv(t)
	c := e.client()
	for range 10 {
		c.do("POST", "/login", url.Values{"email": {"ana@x.com"}, "password": {"mala-mala-mala"}}, nil)
	}
	// Ni siquiera la contraseña correcta pasa mientras dura el bloqueo.
	if code, _, _ := c.do("POST", "/login", url.Values{"email": {"ana@x.com"}, "password": {testPassword}}, nil); code != http.StatusTooManyRequests {
		t.Fatalf("tras 10 fallas: %d", code)
	}
}

func TestSavedSearchesArePrivate(t *testing.T) {
	e := newEnv(t)
	ana, beto := e.client(), e.client()
	ana.login("ana@x.com")
	beto.login("beto@x.com")

	// Ana explora y guarda.
	code, body, _ := ana.do("GET", "/explore?op=venta&barrio=Retiro&tipo=Departamentos", nil, nil)
	if code != 200 || !strings.Contains(body, "USD 125.000") || !strings.Contains(body, "Depto luminoso") {
		t.Fatalf("explorar: %d (mediana o aviso ausentes)", code)
	}
	code, _, h := ana.post("/searches", url.Values{"name": {"Deptos Retiro"}, "op": {"venta"}, "barrio": {"Retiro"}, "tipo": {"Departamentos"}})
	if code != http.StatusSeeOther || !strings.HasPrefix(h.Get("Location"), "/searches/") {
		t.Fatalf("guardar: %d %s", code, h.Get("Location"))
	}
	loc := h.Get("Location")
	if code, body, _ := ana.do("GET", loc, nil, nil); code != 200 || !strings.Contains(body, "Deptos Retiro") || !strings.Contains(body, "2 avisos") {
		t.Fatalf("ver búsqueda: %d", code)
	}
	// Un filtro inválido no se guarda.
	if code, body, _ := ana.post("/searches", url.Values{"name": {"Mal"}, "op": {"venta"}, "pmin": {"500"}, "pmax": {"100"}}); code != http.StatusUnprocessableEntity || !strings.Contains(body, "rango de precio") {
		t.Errorf("filtro inválido: %d", code)
	}

	// Beto no la ve, no la edita ni la borra.
	if code, _, _ := beto.do("GET", loc, nil, nil); code != http.StatusNotFound {
		t.Errorf("beto ve la búsqueda de ana: %d", code)
	}
	if code, _, _ := beto.do("GET", loc+"/export.csv", nil, nil); code != http.StatusNotFound {
		t.Errorf("beto exporta la búsqueda de ana: %d", code)
	}
	if code, _, _ := beto.post(loc, url.Values{"name": {"robada"}, "op": {"venta"}}); code != http.StatusNotFound {
		t.Errorf("beto edita la búsqueda de ana: %d", code)
	}
	beto.post(loc+"/delete", nil)
	if code, _, _ := ana.do("GET", loc, nil, nil); code != 200 {
		t.Errorf("beto borró la búsqueda de ana: %d", code)
	}
	if _, body, _ := beto.do("GET", "/mis-busquedas", nil, nil); strings.Contains(body, "Deptos Retiro") {
		t.Error("la búsqueda de ana aparece en el inicio de beto")
	}

	// CSV: fórmulas neutralizadas.
	code, body, h = ana.do("GET", loc+"/export.csv", nil, nil)
	if code != 200 || !strings.HasPrefix(h.Get("Content-Type"), "text/csv") || !strings.Contains(body, `'=HYPERLINK`) {
		t.Errorf("csv: %d %q", code, body)
	}
	// Ficha del aviso.
	if code, body, _ := ana.do("GET", "/listings/zonaprop/10000001", nil, nil); code != 200 || !strings.Contains(body, "Depto luminoso") || !strings.Contains(body, "al libro con este precio") {
		t.Errorf("ficha: %d", code)
	}
	// Ana borra la suya.
	if code, _, _ := ana.post(loc+"/delete", nil); code != http.StatusSeeOther {
		t.Errorf("borrar: %d", code)
	}
	if code, _, _ := ana.do("GET", loc, nil, nil); code != http.StatusNotFound {
		t.Errorf("después de borrar: %d", code)
	}
}

func TestAdminPages(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	u := domain.CoverageUnit{
		Key: "departamentos-venta-retiro", Every: 7 * 24 * time.Hour, Enabled: true,
		Query: domain.SearchQuery{Operation: domain.OperationSale, PropertyType: "departamentos", Location: "retiro", Sort: domain.SortPriceAsc},
	}
	if _, err := e.db.SaveUnit(ctx, u, time.Now()); err != nil {
		t.Fatal(err)
	}
	a := e.client()
	a.login("admin@x.com")
	if code, body, _ := a.do("GET", "/admin/coverage", nil, nil); code != 200 || !strings.Contains(body, u.Key) {
		t.Fatalf("cobertura: %d", code)
	}
	if code, h := func() (int, string) {
		c, _, h := a.post("/admin/coverage/"+u.Key+"/run", nil)
		return c, h.Get("Location")
	}(); code != http.StatusSeeOther || !strings.Contains(h, "ok=encolada") {
		t.Fatalf("correr ahora: %d %s", code, h)
	}
	if _, _, h := a.post("/admin/coverage/"+u.Key+"/run", nil); !strings.Contains(h.Get("Location"), "ya-en-cola") {
		t.Errorf("segundo pedido: %s", h.Get("Location"))
	}
	if code, body, _ := a.do("GET", "/admin/jobs", nil, map[string]string{"HX-Request": "true"}); code != 200 || !strings.Contains(body, "en cola") || strings.Contains(body, "<html") {
		t.Errorf("jobs (parcial htmx): %d", code)
	}
	a.post("/admin/coverage/"+u.Key+"/pause", nil)
	if got, _, _ := e.db.Unit(ctx, u.Key); got.Enabled {
		t.Error("no se pausó")
	}
	// Alta de usuario desde la web y validaciones.
	if code, _, _ := a.post("/admin/users", url.Values{"email": {"nuevo@x.com"}, "password": {testPassword}, "role": {"user"}}); code != http.StatusSeeOther {
		t.Errorf("alta: %d", code)
	}
	if code, body, _ := a.post("/admin/users", url.Values{"email": {"nuevo@x.com"}, "password": {testPassword}}); code != http.StatusUnprocessableEntity || !strings.Contains(body, "ya existe") {
		t.Errorf("alta repetida: %d", code)
	}
	if code, _, _ := a.post("/admin/users", url.Values{"email": {"corta@x.com"}, "password": {"corta"}}); code != http.StatusUnprocessableEntity {
		t.Errorf("contraseña corta: %d", code)
	}
	if code, _, _ := a.post("/admin/users/status", url.Values{"email": {"admin@x.com"}, "action": {"disable"}}); code != http.StatusUnprocessableEntity {
		t.Errorf("desactivarse a sí mismo: %d", code)
	}
	// Desactivar a ana cierra su sesión.
	ana := e.client()
	ana.login("ana@x.com")
	a.post("/admin/users/status", url.Values{"email": {"ana@x.com"}, "action": {"disable"}})
	if code, _, _ := ana.do("GET", "/favoritos", nil, nil); code != http.StatusSeeOther {
		t.Errorf("usuario desactivado sigue adentro: %d", code)
	}
}

func TestHealthAndHeaders(t *testing.T) {
	e := newEnv(t)
	res, err := http.Get(e.srv.URL + "/healthz")
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusOK || !strings.Contains(res.Header.Get("Content-Security-Policy"), "script-src 'self'") ||
		res.Header.Get("X-Frame-Options") != "DENY" {
		t.Errorf("healthz: %d %v", res.StatusCode, res.Header)
	}
	res, err = http.Get(e.srv.URL + "/static/htmx.min.js")
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusOK || !strings.Contains(res.Header.Get("Cache-Control"), "max-age") {
		t.Errorf("estático: %d", res.StatusCode)
	}
}

func TestPublicAccess(t *testing.T) {
	e := newEnv(t)
	c := e.client()
	// La portada, explorar, la ficha y el CSV son públicos.
	for _, p := range []string{"/", "/explore", "/explore?op=venta&barrio=Retiro", "/listings/zonaprop/10000001", "/explore/export.csv?op=venta", "/signup"} {
		if code, _, _ := c.do("GET", p, nil, nil); code != http.StatusOK {
			t.Errorf("%s anónimo: %d", p, code)
		}
	}
	_, body, _ := c.do("GET", "/", nil, nil)
	if !strings.Contains(body, "Buscar en el libro") || !strings.Contains(body, "Crear cuenta") || strings.Contains(body, "Mis búsquedas") {
		t.Error("la portada debería mostrar el buscador y los botones de cuenta, sin el menú de usuario")
	}
	_, body, _ = c.do("GET", "/explore", nil, nil)
	if !strings.Contains(body, "Depto luminoso") || strings.Contains(body, "Limpiar todo") {
		t.Error("explorar sin filtros debería mostrar los avisos y ningún filtro aplicado")
	}
	// Los filtros aplicados van arriba, cada uno con su link para quitarlo;
	// un barrio escrito a mano se corrige al nombre guardado.
	_, body, _ = c.do("GET", "/explore?op=venta&barrio=retiro&amb=2", nil, nil)
	if !strings.Contains(body, "Quitar filtro: Retiro") || !strings.Contains(body, `href="/explore?amb=2&amp;op=venta"`) ||
		!strings.Contains(body, "Limpiar todo") || !strings.Contains(body, "Depto luminoso") {
		t.Error("explorar con filtros debería listarlos arriba con el link que los quita")
	}
	// Una zona que nadie buscó: se ofrece correr la búsqueda y aportarla.
	_, body, _ = c.do("GET", "/explore?op=alquiler&barrio=Chacarita&amb=2", nil, nil)
	if !strings.Contains(body, "Todavía nadie anotó Chacarita") ||
		!strings.Contains(body, "portero search --operation alquiler --location chacarita --ambientes 2") {
		t.Error("una zona sin datos debería ofrecer aportar la búsqueda")
	}
	// Hay avisos de la zona pero el filtro no deja ninguno: se ofrece aflojarlo.
	_, body, _ = c.do("GET", "/explore?op=venta&barrio=Retiro&amb=7", nil, nil)
	if !strings.Contains(body, "Ningún aviso cumple todos los filtros") || !strings.Contains(body, "Quitar filtro: 7 amb.") ||
		strings.Contains(body, "portero search") {
		t.Error("un filtro demasiado estrecho debería ofrecer quitar filtros, no aportar")
	}
	// Una sola semana de datos: en vez del gráfico, la explicación.
	_, body, _ = c.do("GET", "/explore?op=venta&tab=evolucion", nil, nil)
	if !strings.Contains(body, "Evolución semanal") || !strings.Contains(body, "por ahora hay 1 semana con datos") || strings.Contains(body, "data-chart") {
		t.Error("la evolución con una semana debería explicar que falta historia")
	}
	// La estrella y "guardar" llevan al login (htmx o no).
	code, _, h := c.do("POST", "/favoritos/toggle?aviso=zonaprop/10000001", url.Values{}, map[string]string{
		"HX-Request": "true", "HX-Current-URL": e.srv.URL + "/explore?op=venta",
	})
	if code != http.StatusUnauthorized || h.Get("HX-Redirect") != "/login?next=%2Fexplore%3Fop%3Dventa" {
		t.Errorf("estrella anónima: %d %q", code, h.Get("HX-Redirect"))
	}
	for _, p := range []string{"/mis-busquedas", "/favoritos", "/admin/coverage", "/admin/users"} {
		if code, _, h := c.do("GET", p, nil, nil); code != http.StatusSeeOther || !strings.HasPrefix(h.Get("Location"), "/login") {
			t.Errorf("%s anónimo: %d %s", p, code, h.Get("Location"))
		}
	}
}

func TestSignup(t *testing.T) {
	e := newEnv(t)
	c := e.client()
	form := func(email, p1, p2 string) url.Values {
		return url.Values{"email": {email}, "name": {"Nueva"}, "password": {p1}, "password2": {p2}, "next": {"/favoritos"}}
	}
	if code, body, _ := c.do("POST", "/signup", form("nueva@x.com", testPassword, "otra-clave-123"), nil); code != http.StatusUnprocessableEntity || !strings.Contains(body, "no coinciden") {
		t.Fatalf("contraseñas distintas: %d", code)
	}
	code, _, h := c.do("POST", "/signup", form("Nueva@X.com", testPassword, testPassword), nil)
	if code != http.StatusSeeOther || h.Get("Location") != "/favoritos" {
		t.Fatalf("alta: %d %s", code, h.Get("Location"))
	}
	// Quedó con sesión y como usuario común.
	if code, _, _ := c.do("GET", "/favoritos", nil, nil); code != http.StatusOK {
		t.Errorf("después del alta: %d", code)
	}
	if code, _, _ := c.do("GET", "/admin/coverage", nil, nil); code != http.StatusForbidden {
		t.Errorf("el alta pública no debería ser admin: %d", code)
	}
	// Un email existente da el mensaje genérico.
	other := e.client()
	if code, body, _ := other.do("POST", "/signup", form("ana@x.com", testPassword, testPassword), nil); code != http.StatusUnprocessableEntity || !strings.Contains(body, "No se pudo crear la cuenta") {
		t.Errorf("email repetido: %d", code)
	}
	// Límite: 5 intentos por IP por hora (ya van 3).
	e.client().do("POST", "/signup", form("b@x.com", "corta", "corta"), nil)
	e.client().do("POST", "/signup", form("c@x.com", testPassword, testPassword), nil)
	if code, _, _ := e.client().do("POST", "/signup", form("d@x.com", testPassword, testPassword), nil); code != http.StatusTooManyRequests {
		t.Errorf("6º alta desde la misma IP: %d", code)
	}

	closed := newEnv(t, func(d *web.Deps) { d.SignupClosed = true })
	if code, _, _ := closed.client().do("GET", "/signup", nil, nil); code != http.StatusNotFound {
		t.Errorf("registro cerrado: %d", code)
	}
}

func TestFavorites(t *testing.T) {
	e := newEnv(t)
	ana, beto := e.client(), e.client()
	ana.login("ana@x.com")
	beto.login("beto@x.com")

	// La estrella (htmx) crea la lista "Favoritos" y devuelve el botón encendido.
	code, body, _ := ana.do("POST", "/favoritos/toggle?aviso=zonaprop/10000001", url.Values{}, map[string]string{
		"HX-Request": "true", "X-CSRF-Token": ana.csrf,
	})
	if code != http.StatusOK || !strings.Contains(body, "star-on") || strings.Contains(body, "<html") {
		t.Fatalf("estrella: %d %q", code, body)
	}
	if _, body, _ := ana.do("GET", "/explore?op=venta", nil, nil); !strings.Contains(body, "star-on") {
		t.Error("la tabla no marca el favorito")
	}
	ctx := context.Background()
	var listID string
	_ = e.db.Pool().QueryRow(ctx, `SELECT id::text FROM favorite_lists`).Scan(&listID)

	// El precio baja: la lista muestra el cambio desde que se guardó.
	st := e.db.Exporter(domain.OperationSale)
	area, rooms := 50.0, 2
	if err := st.Write(ctx, domain.Listing{
		Source: "zonaprop",
		ID:     "10000001", URL: "https://www.portal.test/propiedades/x-10000001.html",
		Title: "Depto luminoso", PropertyType: "Departamentos", PostingType: "PROPERTY",
		Prices:   []domain.Price{{Amount: 90_000, Currency: domain.CurrencyUSD, Operation: domain.OperationSale}},
		Features: domain.Features{TotalAreaM2: &area, Rooms: &rooms}, Location: domain.Location{Neighborhood: "Retiro"},
	}); err != nil {
		t.Fatal(err)
	}
	code, body, _ = ana.do("GET", "/favoritos/"+listID, nil, nil)
	if code != http.StatusOK || !strings.Contains(body, "USD 100.000") || !strings.Contains(body, "-10,0 %") {
		t.Fatalf("lista: %d", code)
	}

	// Otra lista desde la ficha, renombrar.
	if code, _, h := ana.post("/favoritos", url.Values{"name": {"Para visitar"}, "aviso": {"zonaprop/10000002"}}); code != http.StatusSeeOther || !strings.HasPrefix(h.Get("Location"), "/listings/zonaprop/10000002") {
		t.Errorf("crear lista desde la ficha: %d %s", code, h.Get("Location"))
	}
	if code, body, _ := ana.post("/favoritos", url.Values{"name": {"Para visitar"}}); code != http.StatusUnprocessableEntity || !strings.Contains(body, "ya tenés una lista") {
		t.Errorf("lista repetida: %d", code)
	}
	if _, body, _ := ana.do("GET", "/listings/zonaprop/10000002", nil, nil); !strings.Contains(body, `btn-on" type="submit" aria-pressed="true"`) || !strings.Contains(body, "Para visitar") {
		t.Error("la ficha no muestra la lista marcada")
	}
	lista := "/favoritos/" + listID
	if code, _, h := ana.post(lista, url.Values{"name": {"Para mudarse"}}); code != http.StatusSeeOther || h.Get("Location") != lista {
		t.Errorf("renombrar: %d %s", code, h.Get("Location"))
	}
	if _, body, _ := ana.do("GET", lista, nil, nil); !strings.Contains(body, "Para mudarse") {
		t.Error("la lista no quedó renombrada")
	}
	// Un nombre repetido o vacío vuelve a la lista con el error.
	for _, name := range []string{"Para visitar", "  "} {
		code, _, h := ana.post(lista, url.Values{"name": {name}})
		if code != http.StatusSeeOther || !strings.HasPrefix(h.Get("Location"), lista+"?error=") {
			t.Errorf("renombrar a %q: %d %s", name, code, h.Get("Location"))
			continue
		}
		if _, body, _ := ana.do("GET", h.Get("Location"), nil, nil); !strings.Contains(body, "alert-error") {
			t.Errorf("renombrar a %q: no muestra el error", name)
		}
	}

	// Beto no ve ni toca las listas de ana.
	if code, _, _ := beto.do("GET", "/favoritos/"+listID, nil, nil); code != http.StatusNotFound {
		t.Errorf("beto ve la lista de ana: %d", code)
	}
	if code, _, _ := beto.post("/favoritos/toggle?aviso=zonaprop/10000002&lista="+listID, nil); code != http.StatusNotFound {
		t.Errorf("beto agrega a la lista de ana: %d", code)
	}
	if code, _, _ := beto.post("/favoritos/"+listID, url.Values{"name": {"robada"}}); code != http.StatusNotFound {
		t.Errorf("beto renombra la lista de ana: %d", code)
	}
	beto.post("/favoritos/"+listID+"/delete", nil)
	beto.post("/favoritos/"+listID+"/quitar?aviso=zonaprop/10000001", nil)
	if _, body, _ := ana.do("GET", "/favoritos/"+listID, nil, nil); !strings.Contains(body, "Depto luminoso") {
		t.Error("beto modificó la lista de ana")
	}

	// Quitar y borrar.
	ana.post("/favoritos/"+listID+"/quitar?aviso=zonaprop/10000001", nil)
	if _, body, _ := ana.do("GET", "/favoritos/"+listID, nil, nil); strings.Contains(body, "Depto luminoso") {
		t.Error("no se quitó el aviso")
	}
	if code, _, _ := ana.post("/favoritos/"+listID+"/delete", nil); code != http.StatusSeeOther {
		t.Errorf("borrar lista: %d", code)
	}
	var items int
	_ = e.db.Pool().QueryRow(ctx, `SELECT COUNT(*) FROM favorite_items i JOIN favorite_lists f ON f.id = i.list_id WHERE f.name = 'Para visitar'`).Scan(&items)
	if items != 1 {
		t.Errorf("la otra lista debería seguir con su aviso: %d", items)
	}
}

func TestStatsPage(t *testing.T) {
	e := newEnv(t)
	c := e.client()
	// Sin conteos: explica cómo activarlos; las secciones por aviso usan los
	// dos avisos de Retiro del entorno (en venta).
	code, body, _ := c.do("GET", "/estadisticas", nil, nil)
	if code != http.StatusOK || !strings.Contains(body, "Todavía no hay conteos") || !strings.Contains(body, "Precio por ambientes") {
		t.Fatalf("sin conteos: %d", code)
	}
	if _, body, _ := c.do("GET", "/estadisticas?op=venta", nil, nil); !strings.Contains(body, "USD 125.000") {
		t.Error("precio por ambientes en venta debería mostrar la mediana de 2 ambientes")
	}

	ctx := context.Background()
	now := time.Now()
	for _, op := range []domain.Operation{domain.OperationRent, domain.OperationTempRent} {
		u := domain.CoverageUnit{
			Key: "conteo:departamentos-" + string(op) + "-capital-federal", Mode: domain.CoverageCount,
			Every: 24 * time.Hour, Enabled: true,
			Query: domain.SearchQuery{Operation: op, PropertyType: "departamentos", Location: "capital-federal", Sort: domain.SortPriceAsc},
		}
		if _, err := e.db.SaveUnit(ctx, u, now); err != nil {
			t.Fatal(err)
		}
		_ = e.db.RecordCount(ctx, u.Key, domain.MarketCount{Source: "zonaprop", Operation: op, PropertyType: "departamentos", Location: "capital-federal", Total: 18_000, At: now})
	}
	// Un solo día: tabla sí, gráfico no.
	_, body, _ = c.do("GET", "/estadisticas", nil, nil)
	if !strings.Contains(body, "18.000") || !strings.Contains(body, "Hay 1 día de conteos") || strings.Contains(body, "Cantidad de avisos de Departamentos en CABA por operación") {
		t.Error("con un día de conteos: tabla sin gráfico")
	}
	// Dos días: aparece el gráfico con una línea por operación.
	_ = e.db.RecordCount(ctx, "conteo:departamentos-alquiler-capital-federal", domain.MarketCount{
		Source:       "zonaprop",
		Operation:    domain.OperationRent,
		PropertyType: "departamentos", Location: "capital-federal", Total: 17_500, At: now.AddDate(0, 0, -1),
	})
	_, body, _ = c.do("GET", "/estadisticas?tipo=departamentos&periodo=365", nil, nil)
	if !strings.Contains(body, "data-chart") || !strings.Contains(body, "Alquiler permanente") || !strings.Contains(body, "Alquiler temporario") {
		t.Error("con dos días de conteos debería haber gráfico")
	}
}

func TestViewsInWeb(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	st := e.db.Exporter(domain.OperationSale)
	area, rooms := 50.0, 2
	measure := func(views, days int, at time.Time) {
		l := domain.Listing{
			Source: "zonaprop",
			ID:     "10000002", URL: "https://www.portal.test/propiedades/x-10000002.html",
			Title: "Depto muy visto", PropertyType: "Departamentos", PostingType: "PROPERTY",
			Prices:   []domain.Price{{Amount: 150_000, Currency: domain.CurrencyUSD, Operation: domain.OperationSale}},
			Features: domain.Features{TotalAreaM2: &area, Rooms: &rooms}, Location: domain.Location{Neighborhood: "Retiro"},
			Views: &views, DaysOnline: &days, ScrapedAt: at,
		}
		if err := st.Write(ctx, l); err != nil {
			t.Fatal(err)
		}
	}
	now := time.Now()
	measure(1000, 20, now.AddDate(0, 0, -7))
	measure(1350, 27, now)

	c := e.client()
	_, body, _ := c.do("GET", "/explore?op=venta&orden=vistas", nil, nil)
	if !strings.Contains(body, "1.350") || !strings.Contains(body, "&#43;350 en 7 días") || !strings.Contains(body, "50,0") {
		t.Error("la tabla debería mostrar vistas, la suba y las vistas por día")
	}
	if i, j := strings.Index(body, "Depto muy visto"), strings.Index(body, "Depto luminoso"); i < 0 || j < 0 || i > j {
		t.Error("ordenado por vistas, el aviso medido va primero")
	}
	_, body, _ = c.do("GET", "/listings/zonaprop/10000002", nil, nil)
	if !strings.Contains(body, "publicado hace 27 días") || !strings.Contains(body, "Vistas acumuladas") || !strings.Contains(body, "&#43;350") {
		t.Error("la ficha debería mostrar vistas, días publicado y el gráfico")
	}
	if _, body, _ := c.do("GET", "/listings/zonaprop/10000001", nil, nil); !strings.Contains(body, "sin medir") {
		t.Error("un aviso sin medir debería explicarlo")
	}
	_, body, _ = c.do("GET", "/estadisticas?op=venta", nil, nil)
	if !strings.Contains(body, "Los más vistos") || !strings.Contains(body, "Depto muy visto") {
		t.Error("el ranking de estadísticas debería incluir el aviso")
	}
	_, body, _ = c.do("GET", "/explore/export.csv?op=venta&orden=vistas", nil, nil)
	if !strings.Contains(body, "vistas,vistas_dia") || !strings.Contains(body, ",1350,50.00,1000,") {
		t.Errorf("csv con vistas: %q", body[:min(len(body), 400)])
	}
}

func TestLoginPage(t *testing.T) {
	e := newEnv(t)
	c := e.client()
	code, body, _ := c.do("GET", "/login?next=/favoritos", nil, nil)
	if code != http.StatusOK || !strings.Contains(body, `value="/favoritos"`) {
		t.Fatalf("login: %d (sin el next)", code)
	}
	// Un next externo no llega al formulario.
	if _, body, _ := c.do("GET", "/login?next=//evil.com", nil, nil); strings.Contains(body, "evil.com") {
		t.Error("el formulario conserva un next externo")
	}
	// Con sesión, /login lleva al inicio.
	c.login("ana@x.com")
	if code, _, h := c.do("GET", "/login", nil, nil); code != http.StatusSeeOther || h.Get("Location") != "/" {
		t.Errorf("login con sesión: %d %s", code, h.Get("Location"))
	}
}

func TestAdminUsers(t *testing.T) {
	e := newEnv(t)
	admin := e.client()
	admin.login("admin@x.com")

	code, body, _ := admin.do("GET", "/admin/users", nil, nil)
	if code != http.StatusOK || !strings.Contains(body, "ana@x.com") || !strings.Contains(body, "beto@x.com") {
		t.Fatalf("listado: %d", code)
	}
	// Alta.
	code, _, h := admin.post("/admin/users", url.Values{"email": {"caro@x.com"}, "name": {"Caro"}, "password": {testPassword}, "role": {"user"}})
	if code != http.StatusSeeOther || h.Get("Location") != "/admin/users?ok=creado" {
		t.Fatalf("alta: %d %s", code, h.Get("Location"))
	}
	if _, body, _ := admin.do("GET", "/admin/users?ok=creado", nil, nil); !strings.Contains(body, "Usuario creado.") || !strings.Contains(body, "caro@x.com") {
		t.Error("el alta no aparece en el listado")
	}
	// Altas inválidas: email repetido, rol desconocido, contraseña corta.
	for name, form := range map[string]url.Values{
		"repetido":   {"email": {"ana@x.com"}, "password": {testPassword}},
		"rol":        {"email": {"dani@x.com"}, "password": {testPassword}, "role": {"root"}},
		"contraseña": {"email": {"eli@x.com"}, "password": {"corta"}},
	} {
		if code, body, _ := admin.post("/admin/users", form); code != http.StatusUnprocessableEntity || !strings.Contains(body, "alert-error") {
			t.Errorf("alta %s: %d", name, code)
		}
	}

	// No se puede desactivar a sí mismo.
	if code, body, _ := admin.post("/admin/users/status", url.Values{"email": {"admin@x.com"}, "action": {"disable"}}); code != http.StatusUnprocessableEntity || !strings.Contains(body, "tu propio usuario") {
		t.Errorf("desactivarse: %d", code)
	}
	// Un email que no existe.
	if code, _, _ := admin.post("/admin/users/status", url.Values{"email": {"nadie@x.com"}, "action": {"disable"}}); code != http.StatusUnprocessableEntity {
		t.Errorf("desactivar inexistente: %d", code)
	}

	// Desactivar corta el ingreso; reactivar lo devuelve.
	caro := e.client()
	caro.login("caro@x.com")
	if code, _, h := admin.post("/admin/users/status", url.Values{"email": {"caro@x.com"}, "action": {"disable"}}); code != http.StatusSeeOther || h.Get("Location") != "/admin/users?ok=actualizado" {
		t.Fatalf("desactivar: %d %s", code, h.Get("Location"))
	}
	if code, _, _ := caro.do("GET", "/mis-busquedas", nil, nil); code != http.StatusSeeOther {
		t.Errorf("la sesión de un usuario desactivado sigue viva: %d", code)
	}
	if code, _, _ := e.client().do("POST", "/login", url.Values{"email": {"caro@x.com"}, "password": {testPassword}}, nil); code != http.StatusUnauthorized {
		t.Errorf("login de usuario desactivado: %d", code)
	}
	admin.post("/admin/users/status", url.Values{"email": {"caro@x.com"}, "action": {"enable"}})
	e.client().login("caro@x.com")
}

// Detrás de un proxy, inventar la primera entrada de X-Forwarded-For no
// esquiva el límite de intentos: cuenta la que agrega el proxy.
func TestLoginRateLimitBehindProxy(t *testing.T) {
	e := newEnv(t, func(d *web.Deps) { d.TrustProxy = true })
	c := e.client()
	for i := range 10 {
		c.do("POST", "/login", url.Values{"email": {"ana@x.com"}, "password": {"mala-mala-mala"}},
			map[string]string{"X-Forwarded-For": fmt.Sprintf("10.0.0.%d, 203.0.113.7", i)})
	}
	code, _, _ := c.do("POST", "/login", url.Values{"email": {"ana@x.com"}, "password": {testPassword}},
		map[string]string{"X-Forwarded-For": "10.9.9.9, 203.0.113.7"})
	if code != http.StatusTooManyRequests {
		t.Fatalf("con la IP del proxy repetida: %d", code)
	}
	// Otra IP real (otro cliente detrás del mismo proxy) no queda bloqueada.
	code, _, _ = c.do("POST", "/login", url.Values{"email": {"ana@x.com"}, "password": {testPassword}},
		map[string]string{"X-Forwarded-For": "203.0.113.8"})
	if code != http.StatusSeeOther {
		t.Errorf("otro cliente: %d", code)
	}
}
