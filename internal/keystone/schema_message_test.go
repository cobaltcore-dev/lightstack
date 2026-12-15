package keystone

import "testing"

// pyString must write what Python's repr writes for a str: the key names of jsonschema's messages
// (SPEC-037 R8). The expectations below were produced by CPython 3.13: repr(s).
func TestPyString(t *testing.T) {
	for _, tc := range []struct{ in, want string }{
		{"x", `'x'`},
		{"it's", `"it's"`},
		{"a'b\"c", `'a\'b"c'`},
		{"back\\slash", `'back\\slash'`},
		{"tab\tnl\n", `'tab\tnl\n'`},
		{"\r", `'\r'`},
		{"\u0001", `'\x01'`},
		{"\u00a0", `'\xa0'`},
		{"é", `'é'`},
		{"\u2028", `'\u2028'`},
		{"\U000e0001", `'\U000e0001'`},
		{"\u007f", `'\x7f'`},
	} {
		if got := pyString(tc.in); got != tc.want {
			t.Errorf("pyString(%q) = %s; want %s", tc.in, got, tc.want)
		}
	}
}
