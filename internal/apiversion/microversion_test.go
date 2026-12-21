package apiversion_test

import (
	"testing"

	"github.com/cobaltcore-dev/lightstack/internal/apiversion"
)

// A microversion is a pair of integers, not a decimal: 2.9 < 2.21 < 2.45 < 2.100. Comparing them
// as floats inverts every single-digit minor (SPEC-025-followup finding A6).
func TestMicroversionOrdering(t *testing.T) {
	mv := func(major, minor int) apiversion.Microversion {
		return apiversion.Microversion{Major: major, Minor: minor}
	}
	ordered := []apiversion.Microversion{mv(2, 1), mv(2, 9), mv(2, 10), mv(2, 21), mv(2, 45), mv(2, 90), mv(2, 100), mv(3, 0)}
	for i, lo := range ordered {
		for j, hi := range ordered {
			if got, want := hi.AtLeast(lo), j >= i; got != want {
				t.Errorf("%s.AtLeast(%s) = %v; want %v", hi, lo, got, want)
			}
		}
	}
}

func TestParseMicroversion(t *testing.T) {
	for _, tc := range []struct {
		in   string
		want apiversion.Microversion
		ok   bool
	}{
		{"2.1", apiversion.Microversion{Major: 2, Minor: 1}, true},
		{"2.9", apiversion.Microversion{Major: 2, Minor: 9}, true}, // minor 9, not 2.90
		{"2.90", apiversion.Microversion{Major: 2, Minor: 90}, true},
		{"2.100", apiversion.Microversion{Major: 2, Minor: 100}, true},
		{"3.0", apiversion.Microversion{Major: 3, Minor: 0}, true},
		{"2", apiversion.Microversion{}, false},
		{"a.b", apiversion.Microversion{}, false},
		{"-1.2", apiversion.Microversion{}, false},
		{"2.x", apiversion.Microversion{}, false},
		{"", apiversion.Microversion{}, false},
	} {
		t.Run(tc.in, func(t *testing.T) {
			got, ok := apiversion.ParseMicroversion(tc.in)
			if ok != tc.ok || got != tc.want {
				t.Errorf("ParseMicroversion(%q) = %v, %v; want %v, %v", tc.in, got, ok, tc.want, tc.ok)
			}
			if ok && got.String() != tc.in {
				t.Errorf("String() = %q; want %q", got.String(), tc.in)
			}
		})
	}
}
