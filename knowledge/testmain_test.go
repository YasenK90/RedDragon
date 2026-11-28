package knowledge

import (
	"os"
	"testing"

	"github.com/Autumn-27/artex/db"
	_ "github.com/jackc/pgx/v5/stdlib"
)

// TestMain gives the knowledge package its own test database (matches the
// server/db package pattern) so semantic E2E tests can run against real
// pgvector without contending with other packages' cleanup.
func TestMain(m *testing.M) {
	db.SuffixTestDatabase("knowledge")
	os.Exit(m.Run())
}

func knowledgeTestDB(t *testing.T) *db.DB {
	t.Helper()
	d, err := db.Open(dbTestDSN(t))
	if err != nil {
		t.Skipf("postgres unavailable (%v) — skipping", err)
	}
	t.Cleanup(func() { d.Close() })
	return d
}

func dbTestDSN(t *testing.T) string {
	t.Helper()
	dsn, _, err := db.DSN()
	if err != nil {
		t.Skipf("no database config (%v) — skipping", err)
	}
	return dsn
}
