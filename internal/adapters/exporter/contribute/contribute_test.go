package contribute

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/pabloalaniz/portero/internal/domain"
	"github.com/pabloalaniz/portero/internal/ports"
)

// fakeServer guarda los aportes recibidos y responde lo que diga status.
type fakeServer struct {
	mu       sync.Mutex
	status   int
	received [][]domain.ContributionLine
	srv      *httptest.Server
}

func newFakeServer(t *testing.T) *fakeServer {
	t.Helper()
	f := &fakeServer{status: http.StatusOK}
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/contributors" {
			f.mu.Lock()
			defer f.mu.Unlock()
			if f.status != http.StatusOK {
				w.WriteHeader(f.status)
				return
			}
			w.WriteHeader(http.StatusCreated)
			_, _ = io.WriteString(w, `{"key":"ptc_test","contributor":{"id":1}}`)
			return
		}
		if r.Header.Get("Authorization") != "Bearer ptc_test" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		f.mu.Lock()
		defer f.mu.Unlock()
		if f.status != http.StatusOK {
			w.WriteHeader(f.status)
			_, _ = io.WriteString(w, `{"error":"no"}`)
			return
		}
		zr, err := gzip.NewReader(r.Body)
		if err != nil {
			t.Errorf("gzip: %v", err)
			return
		}
		var lines []domain.ContributionLine
		dec := json.NewDecoder(zr)
		for {
			var l domain.ContributionLine
			if err := dec.Decode(&l); errors.Is(err, io.EOF) {
				break
			} else if err != nil {
				t.Errorf("decode: %v", err)
				return
			}
			lines = append(lines, l)
		}
		f.received = append(f.received, lines)
		_ = json.NewEncoder(w).Encode(domain.ContributionReceipt{ID: int64(len(f.received)), Status: domain.ContributionAccepted})
	}))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeServer) setStatus(s int) { f.mu.Lock(); f.status = s; f.mu.Unlock() }

// fakeFetcher devuelve un HTML fijo por URL.
type fakeFetcher struct{}

func (fakeFetcher) Name() string { return "fake" }
func (fakeFetcher) Close() error { return nil }
func (fakeFetcher) Fetch(_ context.Context, r ports.FetchRequest) (*ports.FetchResponse, error) {
	return &ports.FetchResponse{RequestedURL: r.URL, FinalURL: r.URL, StatusCode: 200, Body: []byte("<html>" + r.URL + "</html>")}, nil
}

type mem struct {
	ls     []domain.Listing
	closed bool
}

func (m *mem) Write(_ context.Context, ls ...domain.Listing) error {
	m.ls = append(m.ls, ls...)
	return nil
}
func (m *mem) Close() error { m.closed = true; return nil }

func setup(t *testing.T, opts ...func(*Options)) (*fakeServer, *Uploader, ports.Fetcher, *Exporter) {
	t.Helper()
	srv := newFakeServer(t)
	cl, err := NewClient(srv.srv.URL, "ptc_test", "portero/test")
	if err != nil {
		t.Fatal(err)
	}
	up := NewUploader(t.TempDir(), cl, nil)
	rec := NewRecorder()
	o := Options{Uploader: up, Recorder: rec, Command: "search", ClientVersion: "test"}
	for _, f := range opts {
		f(&o)
	}
	return srv, up, CaptureFetcher(fakeFetcher{}, rec, nil), NewExporter(o)
}

func page(t *testing.T, f ports.Fetcher, u string, ids ...string) []domain.Listing {
	t.Helper()
	if _, err := f.Fetch(context.Background(), ports.FetchRequest{URL: u}); err != nil {
		t.Fatal(err)
	}
	var out []domain.Listing
	for _, id := range ids {
		out = append(out, domain.Listing{Source: "zonaprop", ID: id, URL: "https://www.portal.test/propiedades/x-" + id + ".html", SearchURL: u})
	}
	return out
}

func TestTeeUploadsRun(t *testing.T) {
	srv, up, fetch, ex := setup(t)
	local := &mem{}
	tee := NewTee(local, ex, nil)
	ctx := context.Background()
	if err := tee.StartRun(ctx, "venta/departamentos/retiro", time.Now()); err != nil {
		t.Fatal(err)
	}
	p1 := "https://www.portal.test/departamentos-venta-retiro.html"
	p2 := "https://www.portal.test/departamentos-venta-retiro-pagina-2.html"
	if err := tee.Write(ctx, page(t, fetch, p1, "1", "2")...); err != nil {
		t.Fatal(err)
	}
	if err := tee.Write(ctx, page(t, fetch, p2, "3")...); err != nil {
		t.Fatal(err)
	}
	if _, err := tee.FinishRun(ctx, true, time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := tee.Close(); err != nil {
		t.Fatal(err)
	}
	if len(local.ls) != 3 || !local.closed {
		t.Fatalf("salida local: %d avisos, cerrada=%v", len(local.ls), local.closed)
	}
	if len(srv.received) != 1 {
		t.Fatalf("aportes recibidos: %d", len(srv.received))
	}
	lines := srv.received[0]
	if lines[0].Type != domain.LineMeta || lines[0].Meta.SearchKey != "venta/departamentos/retiro" || lines[0].Meta.Command != "search" {
		t.Errorf("meta: %+v", lines[0].Meta)
	}
	last := lines[len(lines)-1]
	if last.Type != domain.LineEnd || !last.End.Complete || last.End.Listings != 3 || last.End.Evidence != 2 {
		t.Errorf("end: %+v", last.End)
	}
	bodies := 0
	for _, l := range lines {
		if l.Type == domain.LineEvidence {
			if l.Evidence.SHA256 == "" || l.Evidence.Kind != domain.EvidenceListingPage {
				t.Errorf("evidencia: %+v", l.Evidence)
			}
			if len(l.Evidence.Body) > 0 {
				bodies++
				if domain.HashBody(l.Evidence.Body) != l.Evidence.SHA256 {
					t.Error("hash no coincide")
				}
			}
		}
	}
	if bodies != 2 {
		t.Errorf("las 2 primeras páginas llevan HTML: %d", bodies)
	}
	if p, _ := up.Pending(); len(p) != 0 {
		t.Errorf("quedaron pendientes: %v", p)
	}
}

func TestUploadFailureKeepsPending(t *testing.T) {
	srv, up, fetch, ex := setup(t)
	srv.setStatus(http.StatusServiceUnavailable)
	ctx := context.Background()
	_ = ex.StartRun(ctx, "k", time.Now())
	_ = ex.Write(ctx, page(t, fetch, "https://www.portal.test/a.html", "1")...)
	if _, err := ex.FinishRun(ctx, false, time.Now()); err != nil {
		t.Fatalf("una subida fallida no es error de la corrida: %v", err)
	}
	if p, _ := up.Pending(); len(p) != 1 {
		t.Fatalf("pendientes: %d", len(p))
	}
	// El servidor vuelve: se sube en el próximo flush.
	srv.setStatus(http.StatusOK)
	if res := up.Flush(ctx); res.Uploaded != 1 || res.Pending != 0 {
		t.Fatalf("flush: %+v", res)
	}
	if p, _ := up.Pending(); len(p) != 0 {
		t.Fatalf("pendientes después: %d", len(p))
	}
}

func TestRejectedIsNotRetried(t *testing.T) {
	srv, up, fetch, ex := setup(t)
	srv.setStatus(http.StatusBadRequest)
	ctx := context.Background()
	_ = ex.Write(ctx, page(t, fetch, "https://www.portal.test/a.html", "1")...) // arranca sola (detail)
	_ = ex.Close()
	if p, _ := up.Pending(); len(p) != 0 {
		t.Fatalf("un rechazo no queda pendiente: %v", p)
	}
	if m, _ := filepath.Glob(filepath.Join(up.dir, "rejected", "*"+pendingExt)); len(m) != 1 {
		t.Fatalf("rechazados: %v", m)
	}
}

func TestLargeRunIsSplitInParts(t *testing.T) {
	srv, _, fetch, ex := setup(t, func(o *Options) { o.MaxListings = 2 })
	ctx := context.Background()
	_ = ex.StartRun(ctx, "k", time.Now())
	_ = ex.Write(ctx, page(t, fetch, "https://www.portal.test/a.html", "1", "2", "3", "4", "5")...)
	if _, err := ex.FinishRun(ctx, true, time.Now()); err != nil {
		t.Fatal(err)
	}
	if len(srv.received) != 3 {
		t.Fatalf("partes: %d", len(srv.received))
	}
	total := 0
	for i, lines := range srv.received {
		end := lines[len(lines)-1].End
		total += end.Listings
		// Solo la última parte puede decir que la corrida fue completa.
		if end.Complete != (i == len(srv.received)-1) {
			t.Errorf("parte %d: complete=%v", i, end.Complete)
		}
	}
	if total != 5 {
		t.Errorf("avisos: %d", total)
	}
}

func TestCredentials(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sub", "contribute.json")
	if _, err := LoadCredentials(path); !errors.Is(err, ErrNotLoggedIn) {
		t.Fatalf("sin archivo: %v", err)
	}
	c := Credentials{Server: "https://portero.example.org", Key: "ptc_x", Off: true}
	if err := SaveCredentials(path, c); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("permisos: %v %v", info.Mode(), err)
	}
	got, err := LoadCredentials(path)
	if err != nil || got != c {
		t.Fatalf("%+v %v", got, err)
	}
}

func TestClientRegister(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/api/v1/contributors" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.WriteHeader(http.StatusCreated)
		_, _ = io.Copy(w, bytes.NewBufferString(`{"key":"ptc_nueva","contributor":{"id":4}}`))
	}))
	defer srv.Close()
	cl, err := NewClient(srv.URL+"/", "", "ua")
	if err != nil {
		t.Fatal(err)
	}
	key, c, err := cl.Register(context.Background())
	if err != nil || key != "ptc_nueva" || c.ID != 4 {
		t.Fatalf("%q %+v %v", key, c, err)
	}
	if _, err := NewClient("ftp://x", "", ""); err == nil {
		t.Error("esquema inválido aceptado")
	}
}

func TestUploaderRegistersKeyOnFirstUpload(t *testing.T) {
	srv := newFakeServer(t)
	cl, err := NewClient(srv.srv.URL, "", "ua") // sin clave
	if err != nil {
		t.Fatal(err)
	}
	creds := filepath.Join(t.TempDir(), "contribute.json")
	up := NewUploader(filepath.Join(filepath.Dir(creds), "spool"), cl, nil).WithRegistration(creds)
	rec := NewRecorder()
	ex := NewExporter(Options{Uploader: up, Recorder: rec})
	fetch := CaptureFetcher(fakeFetcher{}, rec, nil)
	ctx := context.Background()

	// Servidor caído: el aporte queda pendiente y no se guarda ninguna clave.
	srv.setStatus(http.StatusServiceUnavailable)
	_ = ex.Write(ctx, page(t, fetch, "https://www.portal.test/a.html", "1")...)
	_ = ex.Close()
	if _, err := LoadCredentials(creds); !errors.Is(err, ErrNotLoggedIn) {
		t.Fatalf("no debería haber clave: %v", err)
	}
	if p, _ := up.Pending(); len(p) != 1 {
		t.Fatalf("pendientes: %d", len(p))
	}
	// Vuelve: pide la clave, la guarda y sube.
	srv.setStatus(http.StatusOK)
	if res := up.Flush(ctx); res.Uploaded != 1 {
		t.Fatalf("flush: %+v", res)
	}
	c, err := LoadCredentials(creds)
	if err != nil || c.Key != "ptc_test" || c.Server != srv.srv.URL {
		t.Fatalf("credenciales: %+v %v", c, err)
	}
}

// Las partes cerradas se suben mientras la corrida sigue, sin esperar a
// FinishRun.
func TestPartsUploadDuringRun(t *testing.T) {
	srv, up, fetch, ex := setup(t, func(o *Options) { o.MaxListings = 2 })
	ctx := context.Background()
	_ = ex.StartRun(ctx, "k", time.Now())
	_ = ex.Write(ctx, page(t, fetch, "https://www.portal.test/a.html", "1", "2", "3")...)
	up.Wait() // la corrida sigue abierta
	srv.mu.Lock()
	got := len(srv.received)
	srv.mu.Unlock()
	if got != 1 {
		t.Fatalf("partes subidas antes de terminar: %d, quiero 1", got)
	}
	if end := srv.received[0][len(srv.received[0])-1].End; end.Complete || end.Listings != 2 {
		t.Errorf("la parte intermedia va incompleta y con sus avisos: %+v", end)
	}
	if _, err := ex.FinishRun(ctx, true, time.Now()); err != nil {
		t.Fatal(err)
	}
	if len(srv.received) != 2 {
		t.Fatalf("partes al terminar: %d, quiero 2", len(srv.received))
	}
	if end := srv.received[1][len(srv.received[1])-1].End; !end.Complete || end.Listings != 1 {
		t.Errorf("la última parte cierra la corrida: %+v", end)
	}
}

// Si el servidor no responde durante la corrida, las partes quedan
// pendientes y salen todas juntas cuando vuelve.
func TestPartsWaitForServer(t *testing.T) {
	srv, up, fetch, ex := setup(t, func(o *Options) { o.MaxListings = 1 })
	srv.setStatus(http.StatusServiceUnavailable)
	ctx := context.Background()
	_ = ex.StartRun(ctx, "k", time.Now())
	_ = ex.Write(ctx, page(t, fetch, "https://www.portal.test/a.html", "1", "2", "3")...)
	up.Wait()
	srv.setStatus(http.StatusOK)
	if _, err := ex.FinishRun(ctx, true, time.Now()); err != nil {
		t.Fatal(err)
	}
	if len(srv.received) != 3 {
		t.Fatalf("partes: %d, quiero 3", len(srv.received))
	}
	for i, lines := range srv.received {
		if id := lines[len(lines)-2].Listing.ID; id != []string{"1", "2", "3"}[i] {
			t.Errorf("parte %d: aviso %s (las partes se suben en orden)", i, id)
		}
	}
}

// Una corrida cortada de golpe deja un .part sin cerrar: pasado el margen se
// rescata como aporte incompleto.
func TestAbandonedPartIsRecovered(t *testing.T) {
	srv, up, fetch, ex := setup(t)
	ctx := context.Background()
	_ = ex.StartRun(ctx, "k", time.Now())
	_ = ex.Write(ctx, page(t, fetch, "https://www.portal.test/a.html", "1", "2")...)
	// El proceso muere: lo escrito llega al disco, el aporte no se cierra.
	if err := ex.part.zw.Flush(); err != nil {
		t.Fatal(err)
	}
	_ = ex.part.f.Close()

	if p, _ := up.Pending(); len(p) != 0 {
		t.Fatalf("un .part reciente puede ser de una corrida viva: %v", p)
	}
	old := time.Now().Add(-staleParts - time.Hour)
	if err := os.Chtimes(ex.part.path, old, old); err != nil {
		t.Fatal(err)
	}
	if res := up.Flush(ctx); res.Uploaded != 1 {
		t.Fatalf("flush: %+v", res)
	}
	lines := srv.received[0]
	end := lines[len(lines)-1].End
	if lines[0].Meta == nil || lines[0].Meta.SearchKey != "k" || end == nil || end.Complete || end.Listings != 2 || end.Evidence != 1 {
		t.Fatalf("aporte rescatado: meta=%+v end=%+v", lines[0].Meta, end)
	}
	if m, _ := filepath.Glob(filepath.Join(up.dir, "*"+partExt)); len(m) != 0 {
		t.Errorf("quedó el .part: %v", m)
	}
}

// Un .part abandonado sin avisos no se sube: se borra.
func TestAbandonedEmptyPartIsRemoved(t *testing.T) {
	srv, up, _, ex := setup(t)
	_ = ex.StartRun(context.Background(), "k", time.Now())
	_ = ex.part.zw.Flush()
	_ = ex.part.f.Close()
	old := time.Now().Add(-staleParts - time.Hour)
	_ = os.Chtimes(ex.part.path, old, old)
	if res := up.Flush(context.Background()); res.Uploaded != 0 {
		t.Fatalf("flush: %+v", res)
	}
	if m, _ := filepath.Glob(filepath.Join(up.dir, "*")); len(m) != 0 || len(srv.received) != 0 {
		t.Errorf("quedaron archivos o subidas: %v, %d", m, len(srv.received))
	}
}

// Los avisos de una fuente excluida no salen, aunque vayan primero.
func TestExcludedSourceIsNotUploaded(t *testing.T) {
	srv, _, fetch, ex := setup(t, func(o *Options) { o.Excluded = func(id domain.SourceID) bool { return id == "privada" } })
	ls := page(t, fetch, "https://www.portal.test/a.html", "1", "2")
	ls[0].Source = "privada"
	if err := ex.Write(context.Background(), ls...); err != nil {
		t.Fatal(err)
	}
	if err := ex.Close(); err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, lines := range srv.received {
		for _, l := range lines {
			if l.Listing != nil {
				n++
				if l.Listing.Source != "zonaprop" {
					t.Errorf("se aportó %s", l.Listing.Ref())
				}
			}
		}
	}
	if n != 1 {
		t.Errorf("avisos aportados: %d", n)
	}
}
