package apiversion

import (
	"strconv"
	"strings"
)

// Microversion is an OpenStack microversion: a major and a minor, both integers.
//
// A MICROVERSION IS A PAIR OF INTEGERS, NOT A DECIMAL. 2.9 precedes 2.21 precedes 2.45, because the
// minor part counts revisions rather than naming a fraction. An earlier revision of Compute's
// negotiation compared parsed float64s, which inverts that ordering for every single-digit minor: as
// floats 2.9 > 2.45 > 2.21, so a client negotiating 2.3 through 2.9 cleared both of its gates and was
// handed behaviour it had not asked for. Comparison goes through AtLeast, and nothing parses a
// version as a number. Recorded as finding A6 in docs/specs/025-followup/microversion-audit.md.
//
// The zero value is "no version": AtLeast of any real version is false for it.
type Microversion struct {
	Major, Minor int
}

// AtLeast reports whether v is the given version or a later one.
func (v Microversion) AtLeast(o Microversion) bool {
	return v.Major > o.Major || (v.Major == o.Major && v.Minor >= o.Minor)
}

// String renders the version the way clients spell it.
func (v Microversion) String() string {
	return strconv.Itoa(v.Major) + "." + strconv.Itoa(v.Minor)
}

// ParseMicroversion parses "2.21" into its two integers. It reports failure rather than a zero
// version, because a caller that cannot tell the two apart would silently apply the zero.
func ParseMicroversion(s string) (Microversion, bool) {
	majorStr, minorStr, found := strings.Cut(s, ".")
	if !found {
		return Microversion{}, false
	}
	major, majErr := strconv.Atoi(majorStr)
	minor, minErr := strconv.Atoi(minorStr)
	if majErr != nil || minErr != nil || major < 0 || minor < 0 {
		return Microversion{}, false
	}
	return Microversion{Major: major, Minor: minor}, true
}
