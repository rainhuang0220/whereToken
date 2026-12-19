package index

import (
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rainhuang0220/whereToken/internal/adapter"
)

func TestRejectForeignDatabase(t *testing.T) {
	for name, setup := range map[string]string{
		"ledger":    "CREATE TABLE meta(key TEXT PRIMARY KEY, value TEXT NOT NULL); INSERT INTO meta VALUES ('schema','1'); CREATE TABLE facts(id TEXT); INSERT INTO facts VALUES('precious')",
		"lookalike": "CREATE TABLE meta(key TEXT PRIMARY KEY, value TEXT NOT NULL); INSERT INTO meta VALUES ('schema','2'); CREATE TABLE files(id TEXT); CREATE TABLE blobs(id TEXT)",
		"other":     "CREATE TABLE other(id INTEGER)",
	} {
		t.Run(name, func(t *testing.T) {
			p := filepath.Join(t.TempDir(), "private-name.db")
			db, err := sql.Open("sqlite", adapter.SQLiteURI(p, "mode=rwc"))
			if err != nil {
				t.Fatal(err)
			}
			if _, err := db.Exec(setup); err != nil {
				t.Fatal(err)
			}
			if err := db.Close(); err != nil {
				t.Fatal(err)
			}
			before, err := os.ReadFile(p)
			if err != nil {
				t.Fatal(err)
			}
			for _, open := range []func(string) (*Store, error){OpenReadOnly, Open} {
				if st, err := open(p); err == nil {
					st.Close()
					t.Error("opened foreign database")
				} else if strings.Contains(err.Error(), "private-name") {
					t.Error("path leak")
				}
			}
			if err := Wipe(p); err == nil {
				t.Error("wiped foreign database")
			}
			if after, err := os.ReadFile(p); err != nil || string(after) != string(before) {
				t.Error("foreign data lost")
			}
		})
	}
}

func TestWipeRefusesUnownedSidecar(t *testing.T) {
	p := filepath.Join(t.TempDir(), "idx.db")
	st, err := Open(p)
	if err != nil {
		t.Fatal(err)
	}
	st.Close()
	if err := os.WriteFile(p+"-wal", []byte("precious"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := Wipe(p); err == nil {
		t.Error("should refuse ambiguous sidecar")
	}
	if data, err := os.ReadFile(p + "-wal"); err != nil || string(data) != "precious" {
		t.Fatal("lost unrelated sidecar")
	}
}

func TestCheckPaths(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "sensitive")
	if err := CheckPaths(p, filepath.Join(dir, "other")); err != nil {
		t.Fatal(err)
	}
	for _, other := range []string{p, p + "-journal", p + "-wal", p + "-shm", dir + string(os.PathSeparator) + "." + string(os.PathSeparator) + "sensitive"} {
		if err := CheckPaths(other, p); err == nil || strings.Contains(err.Error(), "sensitive") {
			t.Errorf("bad path guard %v", err)
		}
	}
	if err := os.WriteFile(p, []byte("x"), 0600); err != nil {
		t.Fatal(err)
	}
	t.Run("hardlink", func(t *testing.T) {
		link := filepath.Join(dir, "hard")
		if err := os.Link(p, link); err != nil {
			t.Skip(err)
		}
		if CheckPaths(link, p) == nil {
			t.Error("allowed hardlink")
		}
	})
	t.Run("symlink", func(t *testing.T) {
		link := filepath.Join(dir, "link")
		if err := os.Symlink(dir, link); err != nil {
			t.Skip(err)
		}
		if CheckPaths(filepath.Join(link, "new", "missing"), filepath.Join(dir, "new", "missing")) == nil {
			t.Error("allowed directory alias")
		}
		if err := os.Symlink(p+"-wal", p+"-alias"); err != nil {
			t.Fatal(err)
		}
		if CheckPaths(p, p+"-alias") == nil {
			t.Error("allowed dangling sidecar alias")
		}
	})
}

func TestLegacyIndexAndForeignMarker(t *testing.T) {
	p := filepath.Join(t.TempDir(), "idx.db")
	st, err := Open(p)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.db.Exec("DELETE FROM meta WHERE key='kind'"); err != nil {
		t.Fatal(err)
	}
	st.Close()
	st, err = Open(p)
	if err != nil {
		t.Fatal(err)
	}
	var kind string
	if err := st.db.QueryRow("SELECT value FROM meta WHERE key='kind'").Scan(&kind); err != nil || kind != "wheretoken-index" {
		t.Fatalf("no identity after upgrade: %v %s", err, kind)
	}
	if _, err := st.db.Exec("UPDATE meta SET value='other' WHERE key='kind'"); err != nil {
		t.Fatal(err)
	}
	st.Close()
	if st, err := Open(p); err == nil {
		st.Close()
		t.Error("opened other kind")
	}
	if Wipe(p) == nil {
		t.Fatal("deleted other kind")
	}
}

func TestCheckPathsTargetsResolvedSidecar(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "main")
	if err := os.WriteFile(p, []byte("fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	alias := filepath.Join(dir, "alias")
	if err := os.Symlink(p, alias); err != nil {
		t.Skip(err)
	}
	if CheckPaths(alias, p+"-wal") == nil || CheckPaths(p+"-journal", alias) == nil {
		t.Fatal("missed sidecar of resolved target")
	}
}

func TestOpenRejectsUnknownSQLiteIdentity(t *testing.T) {
	p := filepath.Join(t.TempDir(), "other.db")
	st, err := Open(p)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.db.Exec("DELETE FROM meta WHERE key='kind'; PRAGMA application_id=4711"); err != nil {
		t.Fatal(err)
	}
	st.Close()
	if st, err := Open(p); err == nil {
		st.Close()
		t.Error("opened database marked as another application")
	}
	if Wipe(p) == nil {
		t.Fatal("wiped foreign application database")
	}
}

func TestOpenPreservesUnownedSidecar(t *testing.T) {
	for _, suffix := range sidecars {
		t.Run(suffix, func(t *testing.T) {
			p := filepath.Join(t.TempDir(), "idx.db")
			st, err := Open(p)
			if err != nil {
				t.Fatal(err)
			}
			st.Close()
			if err := os.WriteFile(p+suffix, []byte("precious"), 0600); err != nil {
				t.Fatal(err)
			}
			if st, err := OpenReadOnly(p); err == nil {
				st.Close()
			}
			if data, err := os.ReadFile(p + suffix); err != nil || string(data) != "precious" {
				t.Fatal("read-only open removed unrelated sidecar")
			}
			if st, err := Open(p); err == nil {
				st.Close()
			}
			if data, err := os.ReadFile(p + suffix); err != nil || string(data) != "precious" {
				t.Fatal("lost unrelated sidecar")
			}
		})
	}
}

func TestOpenLegacySchemaWithoutMarker(t *testing.T) {
	for _, version := range []string{"1", "2"} {
		t.Run(version, func(t *testing.T) {
			p := filepath.Join(t.TempDir(), "legacy.db")
			db, err := sql.Open("sqlite", adapter.SQLiteURI(p, "mode=rwc"))
			if err != nil {
				t.Fatal(err)
			}
			legacy := strings.ReplaceAll(schemaSQL, "CREATE TABLE", "CREATE TABLE IF NOT EXISTS")
			if _, err := db.Exec(legacy); err != nil {
				t.Fatal(err)
			}
			if _, err := db.Exec("INSERT INTO meta VALUES('schema',?)", version); err != nil {
				t.Fatal(err)
			}
			if _, err := db.Exec("INSERT INTO files VALUES('old',1,2,3,4)"); err != nil {
				t.Fatal(err)
			}
			db.Close()
			st, err := Open(p)
			if err != nil {
				t.Fatal(err)
			}
			defer st.Close()
			offset, err := st.Offset("old")
			if version == "1" && err != sql.ErrNoRows || version == "2" && (err != nil || offset != 4) {
				t.Errorf("offset=%d err=%v", offset, err)
			}
		})
	}
}
