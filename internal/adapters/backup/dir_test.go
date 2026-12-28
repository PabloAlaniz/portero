package backup

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestLatestBackup(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	write := func(name, body string, mod time.Time) {
		t.Helper()
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(p, mod, mod); err != nil {
			t.Fatal(err)
		}
	}

	if _, ok, err := (Dir{Path: dir}).LatestBackup(ctx); err != nil || ok {
		t.Fatalf("carpeta vacía: ok=%v err=%v", ok, err)
	}

	base := time.Date(2026, 11, 1, 3, 0, 0, 0, time.UTC)
	write("portero-1.dump", "x", base)
	write("portero-2.dump", "x", base.Add(24*time.Hour))
	write("portero-3.dump", "", base.Add(48*time.Hour))                       // vacío: un pg_dump a medias
	write("notas.txt", "x", base.Add(72*time.Hour))                           // no es un backup
	if err := os.Mkdir(filepath.Join(dir, "viejo.dump"), 0o700); err != nil { // directorio, no cuenta
		t.Fatal(err)
	}

	got, ok, err := (Dir{Path: dir}).LatestBackup(ctx)
	if err != nil || !ok || !got.Equal(base.Add(24*time.Hour)) {
		t.Fatalf("got=%v ok=%v err=%v", got, ok, err)
	}

	if _, _, err := (Dir{Path: filepath.Join(dir, "no-existe")}).LatestBackup(ctx); err == nil {
		t.Error("una carpeta inexistente debería dar error")
	}
}
