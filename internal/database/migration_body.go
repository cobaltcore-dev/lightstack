package database

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Every migration from the squash on — the baseline, each release migration and the open release
// migration — has one shape (SPEC-032 data-model §4):
//
//	-- <header>
//	-- checksum: <SHA-256 of BODY, lower-case hex>
//	<BODY>
//	INSERT INTO applied_migrations (version, checksum) VALUES (<N>, '<checksum>');
//
// The record row is part of the migration's own SQL, so it commits in the migration's transaction:
// golang-migrate runs a PostgreSQL file as one multi-statement simple query (one implicit
// transaction) and wraps each SQLite file in a transaction. No crash and no second node can see a
// migration without its record. The stale-database guard compares the record a database holds for
// its version with the checksum header of the file the view serves for that version (FR-019,
// FR-020); the header line before it differs between the open and the frozen form of a migration,
// which is why only BODY is checksummed.

const checksumPrefix = "-- checksum: "

// checksumBody is the lower-case hex SHA-256 of a migration's body.
func checksumBody(body []byte) string {
	sum := sha256.Sum256(body)
	return hex.EncodeToString(sum[:])
}

// renderUp builds the up file of a post-squash migration: the header line, the checksum of body,
// body itself, and the statement that records the migration in applied_migrations. header is the
// comment text without its leading "-- ".
func renderUp(header string, version uint64, body []byte) []byte {
	sum := checksumBody(body)
	var b bytes.Buffer
	fmt.Fprintf(&b, "-- %s\n%s%s\n", header, checksumPrefix, sum)
	writeBody(&b, body)
	fmt.Fprintf(&b, "%s\n", recordStatement(version, sum))
	return b.Bytes()
}

// recordStatement is the last line of version's up file: it records the migration, with checksum, in
// applied_migrations.
func recordStatement(version uint64, checksum string) string {
	return fmt.Sprintf("INSERT INTO applied_migrations (version, checksum) VALUES (%d, '%s');", version, checksum)
}

// renderDown builds the down file of a post-squash migration: the header line, the statement that
// removes the migration's record, then body.
func renderDown(header string, version uint64, body []byte) []byte {
	var b bytes.Buffer
	fmt.Fprintf(&b, "-- %s\nDELETE FROM applied_migrations WHERE version = %d;\n", header, version)
	writeBody(&b, body)
	return b.Bytes()
}

// headerFor is the header of an assembled or frozen migration: the marker itself when one of its
// fragments asked for foreign keys off — a marked migration's first line is the marker, as a
// numbered marked file's is — and header otherwise. The kind of a migration comes from its file
// name, so nothing reads the header's text.
func headerFor(header string, marked bool) string {
	if marked {
		return strings.TrimPrefix(foreignKeysOffMarker, "-- ")
	}
	return header
}

// writeBody writes body and, when it does not end with one, a newline, so whatever follows starts
// on its own line. renderUp and renderDown add it after the checksummed BODY; between fragments it
// is part of the BODY (fragmentBody).
func writeBody(b *bytes.Buffer, body []byte) {
	b.Write(body)
	if len(body) > 0 && body[len(body)-1] != '\n' {
		b.WriteByte('\n')
	}
}

// parseChecksumHeader returns the checksum an up file records: the 64 lower-case hex digits after
// "-- checksum: " on its second line. Migrations have LF line endings in every checkout
// (.gitattributes), since the checksum covers BODY's bytes.
func parseChecksumHeader(up []byte) (string, error) {
	lines := strings.SplitN(string(up), "\n", 3)
	if len(lines) < 2 {
		return "", fmt.Errorf("migration has no checksum header: it ends before its second line")
	}
	line := lines[1]
	if !strings.HasPrefix(line, checksumPrefix) {
		return "", fmt.Errorf("migration has no checksum header: its second line must start with %q", checksumPrefix)
	}
	sum := strings.TrimPrefix(line, checksumPrefix)
	if len(sum) != sha256.Size*2 || !isLowerHex(sum) {
		return "", fmt.Errorf("migration checksum header %q is not 64 lower-case hex digits", line)
	}
	return sum, nil
}

func isLowerHex(s string) bool {
	for _, r := range s {
		if (r < '0' || r > '9') && (r < 'a' || r > 'f') {
			return false
		}
	}
	return true
}

// verifyUp checks that up, version's up file, is what renderUp writes: a comment line, the checksum
// header, BODY and the record statement, the header being BODY's checksum and the record carrying it
// and version. The stale-database guard trusts the header (migrationView.staleness), so a migration
// edited without being regenerated would otherwise go unnoticed, and a database that applied the
// earlier content would carry on without the change (FR-020). The first line is outside the
// checksum, so it may hold nothing but one comment of printable text: PostgreSQL ends a "--" comment
// at a carriage return as well as at a line feed, and SQL after one would run unchecked.
func verifyUp(version uint64, up []byte) error {
	sum, err := parseChecksumHeader(up)
	if err != nil {
		return err
	}
	header, rest, _ := strings.Cut(string(up), "\n")
	if !strings.HasPrefix(header, "-- ") {
		return fmt.Errorf("its first line must be a comment, since the checksum does not cover it")
	}
	if i := strings.IndexFunc(header, unicode.IsControl); i >= 0 {
		r, _ := utf8.DecodeRuneInString(header[i:])
		return fmt.Errorf("its first line holds the control character %q: it must be one comment of printable "+
			"text, since the checksum does not cover it and PostgreSQL ends a comment at a carriage return", r)
	}
	_, rest, _ = strings.Cut(rest, "\n") // past the checksum header
	// Whatever BODY is, a newline ends it before the record statement (writeBody), so the record
	// statement is the last line.
	split := strings.LastIndex(strings.TrimSuffix(rest, "\n"), "\n") + 1
	body, record := rest[:split], rest[split:]
	if !bodyMatches(body, sum) {
		return fmt.Errorf("its body has checksum %s, but its checksum header says %s", checksumBody([]byte(body)), sum)
	}
	if want := recordStatement(version, sum); record != want+"\n" {
		return fmt.Errorf("its last line must be %s", want)
	}
	return nil
}

// bodyMatches reports whether lines, what stands between an up file's checksum header and its record
// statement, is a BODY whose checksum is sum: BODY itself, or BODY and the newline writeBody adds
// when BODY does not end with one.
func bodyMatches(lines, sum string) bool {
	if checksumBody([]byte(lines)) == sum {
		return true
	}
	body, added := strings.CutSuffix(lines, "\n")
	return added && body != "" && !strings.HasSuffix(body, "\n") && checksumBody([]byte(body)) == sum
}
