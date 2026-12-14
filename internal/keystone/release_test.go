package keystone

import "github.com/cobaltcore-dev/lightstack/internal/apiversion/apiversiontest"

// testRelease is the entry this package's tests build services with: the one api_version "actual"
// selects (SPEC-036).
var testRelease = apiversiontest.Actual()
