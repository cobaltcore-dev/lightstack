package database

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Demo fragments for TestFragmentForeignKeysOff: fkDemo creates a parent and a child that references it
// with ON DELETE CASCADE, and a row in each; fkRebuild rebuilds the parent on SQLite — the change
// SQLite can only make by dropping the table — and adds a column on PostgreSQL. With foreign keys on,
// the rebuild's DROP TABLE would delete the child's row through its cascade.
const (
	fkDemoUp = `CREATE TABLE fk_parent (id TEXT PRIMARY KEY);
CREATE TABLE fk_child (id TEXT PRIMARY KEY, parent_id TEXT REFERENCES fk_parent(id) ON DELETE CASCADE);
INSERT INTO fk_parent (id) VALUES ('p');
INSERT INTO fk_child (id, parent_id) VALUES ('c', 'p');
`
	fkDemoDown        = "DROP TABLE fk_child;\nDROP TABLE fk_parent;\n"
	fkRebuildSQLiteUp = foreignKeysOffMarker + `
CREATE TABLE fk_parent_new (id TEXT PRIMARY KEY, extra TEXT);
INSERT INTO fk_parent_new (id) SELECT id FROM fk_parent;
DROP TABLE fk_parent;
ALTER TABLE fk_parent_new RENAME TO fk_parent;
`
	fkRebuildSQLiteDown = foreignKeysOffMarker + `
CREATE TABLE fk_parent_old (id TEXT PRIMARY KEY);
INSERT INTO fk_parent_old (id) SELECT id FROM fk_parent;
DROP TABLE fk_parent;
ALTER TABLE fk_parent_old RENAME TO fk_parent;
`
)

// fkDemoFolder is a migrations folder — the real numbered files — with the demo fragments, and extra
// files on top.
func fkDemoFolder(t *testing.T, extra map[string]string) string {
	t.Helper()
	dir, _ := copyMigrationFiles(t)
	files := map[string]string{
		"next/20990101000000-1-fk-demo.up.sql":               fkDemoUp,
		"next/20990101000000-1-fk-demo.down.sql":             fkDemoDown,
		"next/20990101000001-1-fk-rebuild.sqlite.up.sql":     fkRebuildSQLiteUp,
		"next/20990101000001-1-fk-rebuild.sqlite.down.sql":   fkRebuildSQLiteDown,
		"next/20990101000001-1-fk-rebuild.postgres.up.sql":   "ALTER TABLE fk_parent ADD COLUMN extra TEXT;\n",
		"next/20990101000001-1-fk-rebuild.postgres.down.sql": "ALTER TABLE fk_parent DROP COLUMN extra;\n",
	}
	for name, sql := range extra {
		files[name] = sql
	}
	writeFiles(t, dir, files)
	return dir
}

// tableRows counts the rows of table in the SQLite file at path, -1 when the table does not exist.
func tableRows(t *testing.T, path, table string) int {
	t.Helper()
	db := openSQLiteFile(t, context.Background(), path)
	var exists int
	if err := db.QueryRow(`SELECT count(*) FROM sqlite_master WHERE type = 'table' AND name = ?`, table).Scan(&exists); err != nil {
		t.Fatal(err)
	}
	if exists == 0 {
		return -1
	}
	var n int
	if err := db.QueryRow(`SELECT count(*) FROM ` + table).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// TestFragmentForeignKeysOff pins SPEC-035 FR-030: a .sqlite fragment whose first line is the
// foreign-keys-off marker makes the open release migration, and the release migration frozen from it,
// run with foreign keys off on SQLite — so a rebuild of a referenced table keeps the referencing rows,
// and a dangling reference is refused before anything commits. The marker is refused where it would
// mean nothing or be missed.
func TestFragmentForeignKeysOff(t *testing.T) {
	t.Run("a rebuild of a referenced table keeps the referencing rows, rolls back and applies again", func(t *testing.T) {
		dir := fkDemoFolder(t, nil)
		path := filepath.Join(t.TempDir(), "fk.db")
		if err := MigrateUp(sqliteURL(path), dir); err != nil {
			t.Fatalf("MigrateUp: %v", err)
		}
		if n := tableRows(t, path, "fk_child"); n != 1 {
			t.Fatalf("fk_child holds %d rows after the rebuild; want 1 (the rebuild ran with foreign keys on)", n)
		}
		if err := MigrateDown(sqliteURL(path), dir); err != nil {
			t.Fatalf("MigrateDown: %v", err)
		}
		if n := tableRows(t, path, "fk_parent"); n != -1 {
			t.Fatalf("fk_parent survived the rollback (%d rows)", n)
		}
		if err := MigrateUp(sqliteURL(path), dir); err != nil {
			t.Fatalf("MigrateUp again: %v", err)
		}
		if n := tableRows(t, path, "fk_child"); n != 1 {
			t.Fatalf("fk_child holds %d rows after reapplying; want 1", n)
		}
	})

	t.Run("a marker line with trailing whitespace is the marker, honoured and frozen", func(t *testing.T) {
		dir := fkDemoFolder(t, map[string]string{
			"next/20990101000001-1-fk-rebuild.sqlite.up.sql": strings.Replace(fkRebuildSQLiteUp, foreignKeysOffMarker+"\n",
				foreignKeysOffMarker+" \r\n", 1),
		})
		path := filepath.Join(t.TempDir(), "fk.db")
		if err := MigrateUp(sqliteURL(path), dir); err != nil {
			t.Fatalf("MigrateUp: %v", err)
		}
		if n := tableRows(t, path, "fk_child"); n != 1 {
			t.Fatalf("fk_child holds %d rows after the rebuild; want 1 (the marker was not honoured)", n)
		}
		res, err := Freeze(dir, "v9.9.9")
		if err != nil {
			t.Fatalf("Freeze: %v", err)
		}
		for _, name := range res.Written {
			data, err := os.ReadFile(filepath.Join(dir, name))
			if err != nil {
				t.Fatal(err)
			}
			if first, _, _ := strings.Cut(string(data), "\n"); strings.Contains(name, ".sqlite.") && first != foreignKeysOffMarker {
				t.Errorf("%s: first line %q; want the marker", name, first)
			}
			if bytes.Count(data, []byte(foreignKeysOffMarker)) > 1 {
				t.Errorf("%s carries the marker in its body as well", name)
			}
		}
	})

	t.Run("a dangling reference is refused and nothing commits", func(t *testing.T) {
		dir := fkDemoFolder(t, map[string]string{
			"next/20990101000002-1-fk-dangle.sqlite.up.sql":     foreignKeysOffMarker + "\nINSERT INTO fk_child (id, parent_id) VALUES ('d', 'nobody');\n",
			"next/20990101000002-1-fk-dangle.sqlite.down.sql":   "DELETE FROM fk_child WHERE id = 'd';\n",
			"next/20990101000002-1-fk-dangle.postgres.up.sql":   "SELECT 1;\n",
			"next/20990101000002-1-fk-dangle.postgres.down.sql": "SELECT 1;\n",
		})
		path := filepath.Join(t.TempDir(), "fk.db")
		err := MigrateUp(sqliteURL(path), dir)
		if err == nil || !strings.Contains(err.Error(), "dangling") {
			t.Fatalf("MigrateUp with a dangling reference: %v; want the foreign_key_check refusal", err)
		}
		if n := tableRows(t, path, "fk_parent"); n != -1 {
			t.Errorf("the refused migration left fk_parent behind (%d rows)", n)
		}
	})

	t.Run("freeze writes the marker on the SQLite release file's first line", func(t *testing.T) {
		dir := fkDemoFolder(t, nil)
		res, err := Freeze(dir, "v9.9.9")
		if err != nil {
			t.Fatalf("Freeze: %v", err)
		}
		for _, name := range res.Written {
			data, err := os.ReadFile(filepath.Join(dir, name))
			if err != nil {
				t.Fatal(err)
			}
			first, _, _ := strings.Cut(string(data), "\n")
			marked := first == foreignKeysOffMarker
			if strings.Contains(name, ".sqlite.") != marked {
				t.Errorf("%s: first line %q; want the marker exactly on the SQLite files", name, first)
			}
			if strings.HasSuffix(name, ".up.sql") {
				if err := verifyUp(res.Version, data); err != nil {
					t.Errorf("%s does not verify: %v", name, err)
				}
			}
		}
		path := filepath.Join(t.TempDir(), "frozen.db")
		if err := MigrateUp(sqliteURL(path), dir); err != nil {
			t.Fatalf("MigrateUp of the frozen release: %v", err)
		}
		if n := tableRows(t, path, "fk_child"); n != 1 {
			t.Errorf("fk_child holds %d rows after the frozen release; want 1", n)
		}
	})

	for _, tc := range []struct{ name, file, sql string }{
		{"on a PostgreSQL fragment", "next/20990101000003-1-fk-pg.postgres.up.sql", foreignKeysOffMarker + "\nSELECT 1;\n"},
		{"on a plain fragment", "next/20990101000003-1-fk-pg.up.sql", foreignKeysOffMarker + "\nSELECT 1;\n"},
		{"on a fragment's second line", "next/20990101000003-1-fk-pg.sqlite.up.sql", "SELECT 1;\n" + foreignKeysOffMarker + "\n"},
	} {
		t.Run("the marker is refused "+tc.name, func(t *testing.T) {
			dir, _ := copyMigrationFiles(t)
			files := map[string]string{tc.file: tc.sql}
			down := strings.Replace(tc.file, ".up.sql", ".down.sql", 1)
			files[down] = "SELECT 1;\n"
			if strings.Contains(tc.file, ".postgres.") {
				files["next/20990101000003-1-fk-pg.sqlite.up.sql"] = "SELECT 1;\n"
				files["next/20990101000003-1-fk-pg.sqlite.down.sql"] = "SELECT 1;\n"
			}
			if strings.Contains(tc.file, ".sqlite.") {
				files["next/20990101000003-1-fk-pg.postgres.up.sql"] = "SELECT 1;\n"
				files["next/20990101000003-1-fk-pg.postgres.down.sql"] = "SELECT 1;\n"
			}
			writeFiles(t, dir, files)
			err := MigrateUp(sqliteURL(filepath.Join(t.TempDir(), "fk.db")), dir)
			if err == nil || !strings.Contains(err.Error(), filepath.Base(tc.file)) {
				t.Fatalf("MigrateUp: %v; want a refusal naming %s", err, filepath.Base(tc.file))
			}
		})
	}
}
