package common

import "database/sql"

// NullString renders a sql.NullString the way the OpenStack APIs do: null
// when the column is NULL, the string otherwise. Emitting ns.String
// unconditionally turns a NULL into "" — a value the APIs never produce for
// optional string fields, and one the CLI renders differently from a real
// empty string (SPEC-031).
func NullString(ns sql.NullString) any {
	if !ns.Valid {
		return nil
	}
	return ns.String
}

// NullIfEmpty binds "" as NULL: an optional column left unset stores NULL, not "", which a uuid
// column would refuse and a text column would keep as a value.
func NullIfEmpty(s string) any {
	if s == "" {
		return nil
	}
	return s
}
