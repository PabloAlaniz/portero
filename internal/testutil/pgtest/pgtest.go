// Package pgtest da a cada test un esquema de Postgres propio y vacío.
//
// Los tests que lo usan se saltean si no está PORTERO_PG_TEST_DSN, p. ej.:
//
//	docker run -d --name portero-pg -p 127.0.0.1:55432:5432 \
//	  -e POSTGRES_USER=portero -e POSTGRES_PASSWORD=portero -e POSTGRES_DB=portero postgres:17
//	export PORTERO_PG_TEST_DSN=postgres://portero:portero@127.0.0.1:55432/portero?sslmode=disable
package pgtest

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"os"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
)

// EnvDSN es la variable con la base de pruebas.
const EnvDSN = "PORTERO_PG_TEST_DSN"

// DSN crea un esquema nuevo, lo borra al terminar el test y devuelve una
// URL de conexión cuyo search_path apunta a ese esquema.
func DSN(t testing.TB) string {
	t.Helper()
	base := os.Getenv(EnvDSN)
	if base == "" {
		t.Skip(EnvDSN + " no definida: test de Postgres salteado")
	}
	b := make([]byte, 6)
	_, _ = rand.Read(b)
	schema := "t_" + hex.EncodeToString(b)
	ctx := context.Background()
	conn, err := pgx.Connect(ctx, base)
	if err != nil {
		t.Fatalf("conectando a %s: %v", EnvDSN, err)
	}
	defer conn.Close(ctx)
	if _, err := conn.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		c, err := pgx.Connect(context.Background(), base)
		if err != nil {
			return
		}
		defer c.Close(context.Background())
		_, _ = c.Exec(context.Background(), "DROP SCHEMA "+schema+" CASCADE")
	})
	sep := "?"
	if strings.Contains(base, "?") {
		sep = "&"
	}
	return base + sep + "search_path=" + schema
}
