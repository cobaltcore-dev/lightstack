package keystone

import (
	"encoding/json"
	"fmt"
	"strings"
	"unicode"
)

// Keystone's request-body refusals, reproduced for the bodies Lightstack checks against upstream's
// JSON schemas (SPEC-037 research.md R8). Keystone's validator answers "Invalid input for field
// '<path>': <jsonschema message>", or the bare jsonschema message when the path is empty. Lightstack
// writes the first line of that message: upstream appends jsonschema's schema and instance dump,
// which would echo a secret back. A mistyped value is quoted as the client sent it, in JSON, where
// jsonschema writes Python's repr of it; key names are written as Python writes them.

// invalidJSONBody is keystone's json_body refusal of a body that is not a JSON object.
const invalidJSONBody = "Expecting to find valid JSON in request body. The server could not comply with the " +
	"request since it is either malformed or otherwise incorrect. The client is assumed to be in error."

// schemaFieldMessage is keystone's validator message for an error at path.
func schemaFieldMessage(path, message string) string {
	return "Invalid input for field '" + path + "': " + message
}

// notOfType is jsonschema's type message for the JSON value raw, quoted as the client sent it.
func notOfType(raw json.RawMessage, typ string) string {
	return string(raw) + " is not of type '" + typ + "'"
}

// additionalProperties is jsonschema's message for keys a schema does not allow, named sorted.
func additionalProperties(keys []string) string {
	quoted := make([]string, len(keys))
	for i, k := range keys {
		quoted[i] = pyString(k)
	}
	verb := "was"
	if len(keys) > 1 {
		verb = "were"
	}
	return fmt.Sprintf("Additional properties are not allowed (%s %s unexpected)", strings.Join(quoted, ", "), verb)
}

// pyString writes s as Python's repr writes a str: in pyQuote's quotes, with pyEscape's escapes.
func pyString(s string) string {
	quote := pyQuote(s)
	var b strings.Builder
	b.WriteRune(quote)
	for _, r := range s {
		b.WriteString(pyEscape(r, quote))
	}
	b.WriteRune(quote)
	return b.String()
}

// pyQuote is the quote Python's repr puts around s: double when s holds a single quote and no double
// quote, else single.
func pyQuote(s string) rune {
	if strings.ContainsRune(s, '\'') && !strings.ContainsRune(s, '"') {
		return '"'
	}
	return '\''
}

// pyEscape writes r as Python's repr writes it inside quote: a backslash before the quote and the
// backslash, \t \n \r, and \x, \u or \U escapes for characters that do not print. Space prints; other
// space separators do not.
func pyEscape(r, quote rune) string {
	switch {
	case r == quote || r == '\\':
		return `\` + string(r)
	case r == '\t':
		return `\t`
	case r == '\n':
		return `\n`
	case r == '\r':
		return `\r`
	case r == ' ' || unicode.IsPrint(r) && !unicode.Is(unicode.Zs, r):
		return string(r)
	case r <= 0xff:
		return fmt.Sprintf(`\x%02x`, r)
	case r <= 0xffff:
		return fmt.Sprintf(`\u%04x`, r)
	}
	return fmt.Sprintf(`\U%08x`, r)
}
