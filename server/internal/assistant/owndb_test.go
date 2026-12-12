package assistant

import (
	"context"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/nwverse/persona/server/internal/assistant/owndb"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/db/dbtest"
)

// newDatabase is a database of its own next to the test's, dropped at the end.
func newDatabase(t *testing.T) string {
	t.Helper()
	base := os.Getenv(dbtest.Env)
	if base == "" {
		t.Skip(dbtest.Env + " not set")
	}
	name := dbtest.Scratch(base) // under the run's name: swept with it when the run is killed (#18958)
	url, err := db.WithDatabase(base, name)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.EnsureDatabase(context.Background(), url); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if admin, err := pgx.Connect(context.Background(), base); err == nil {
			_, _ = admin.Exec(context.Background(), `DROP DATABASE IF EXISTS "`+name+`" WITH (FORCE)`)
			_ = admin.Close(context.Background())
		}
	})
	return url
}

var migratedTemplates = struct {
	sync.Mutex
	dbs map[db.Sets]string
}{dbs: map[db.Sets]string{}}

// freshOnly names the tests (and so their subtests) that asked for freshDatabases.
var freshOnly sync.Map

// freshDatabases has newMigratedDatabase give t and its subtests new copies of the template, dropped when they end,
// instead of databases other tests gave back (dbtest.Copy): for a test that changes a database's structure on purpose
// (a trigger or a constraint that makes a write fail, a table it renames or drops, the move to a database of the
// manager's own), so that its database is never handed on, even when it undid the change.
func freshDatabases(t *testing.T) {
	t.Helper()
	freshOnly.Store(t.Name(), true)
	t.Cleanup(func() { freshOnly.Delete(t.Name()) })
}

// wantsFresh says whether t or a test it runs under asked for freshDatabases.
func wantsFresh(t testing.TB) bool {
	for name := t.Name(); ; {
		if _, ok := freshOnly.Load(name); ok {
			return true
		}
		i := strings.LastIndex(name, "/")
		if i < 0 {
			return false
		}
		name = name[:i]
	}
}

// newMigratedDatabase is a database of its own next to the test's with sets' migrations applied, a copy of a template
// migrated once per test binary. When the test ends it goes back for the binary's next test (dbtest.Return): emptied
// once it is found to be what a fresh copy is, or dropped. A test that changes the structure on purpose calls
// freshDatabases first; tests needing an unmigrated database must call newDatabase instead.
func newMigratedDatabase(t testing.TB, sets db.Sets) string {
	t.Helper()
	base := os.Getenv(dbtest.Env)
	if base == "" {
		t.Skip(dbtest.Env + " not set")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	migratedTemplates.Lock()
	tpl, ok := migratedTemplates.dbs[sets]
	if !ok {
		url, err := dbtest.Template(ctx, base)
		if err != nil {
			migratedTemplates.Unlock()
			t.Fatal(err)
		}
		d, err := db.Open(ctx, url, sets)
		if err != nil {
			migratedTemplates.Unlock()
			t.Fatal(err)
		}
		d.Close()
		tpl = db.DatabaseName(url)
		migratedTemplates.dbs[sets] = tpl
	}
	migratedTemplates.Unlock()
	if wantsFresh(t) {
		name := dbtest.Scratch(base) // under the run's name: swept with it when the run is killed (#18958)
		url, err := dbtest.Clone(ctx, base, tpl, name)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			if admin, err := pgx.Connect(context.Background(), base); err == nil {
				_, _ = admin.Exec(context.Background(), `DROP DATABASE IF EXISTS "`+name+`" WITH (FORCE)`)
				_ = admin.Close(context.Background())
			}
		})
		return url
	}
	url, err := dbtest.Copy(ctx, base, tpl)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		if err := dbtest.Return(dbtest.ForTest(ctx, t.Name()), base, url); err != nil {
			t.Logf("dbtest: database not reused: %v", err)
		}
	})
	return url
}

func execIn(t *testing.T, url, q string) {
	t.Helper()
	c, err := pgx.Connect(context.Background(), url+"&application_name=persona-test")
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close(context.Background())
	if _, err := c.Exec(context.Background(), q); err != nil {
		t.Fatalf("%s: %v", q, err)
	}
}

func countIn(t *testing.T, url, q string) int {
	t.Helper()
	c, err := pgx.Connect(context.Background(), url+"&application_name=persona-test")
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close(context.Background())
	var n int
	if err := c.QueryRow(context.Background(), q).Scan(&n); err != nil {
		t.Fatalf("%s: %v", q, err)
	}
	return n
}

// Two hubs on one Postgres server never share the manager's second database. The container's half is
// internal/assistant/owndb's TestOwnContainerIDs; this half stays here, the one path the legacy name it checks is
// registered for (scripts/compatibility-identifiers.json).
func TestOwnDatabaseNames(t *testing.T) {
	if n := owndb.OwnDatabaseName("postgres://u:p@[fd00::20]:5432/jarvis?sslmode=disable"); n != "jarvis_manager" {
		t.Errorf("second database %s", n)
	}
	if n := owndb.OwnDatabaseName("postgres://u:p@[fd00::20]:5432/" + strings.Repeat("x", 70)); len(n) > 63 {
		t.Errorf("too long: %d", len(n))
	}
}
