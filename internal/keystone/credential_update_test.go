package keystone

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/iotest"

	"github.com/google/uuid"
)

// SPEC-037 US2, FR-010, FR-011: PATCH /v3/credentials/{id} takes {"credential": {"blob": <string>}}
// and nothing else, under both values. The body is checked before authorization, in upstream's order,
// and a refusal answers the first line of upstream's message and changes nothing (research.md R8).

const validJSONMessage = "Expecting to find valid JSON in request body. The server could not comply with the " +
	"request since it is either malformed or otherwise incorrect. The client is assumed to be in error."

// credentialRow is what a refused PATCH must leave untouched.
type credentialRow struct{ UserID, Type, Blob, ProjectID string }

func readCredential(t *testing.T, id string) credentialRow {
	t.Helper()
	var r credentialRow
	var project *string
	if err := testPool.QueryRow(context.Background(),
		"SELECT user_id, type, blob, project_id FROM credentials WHERE id = $1", id,
	).Scan(&r.UserID, &r.Type, &r.Blob, &project); err != nil {
		t.Fatalf("read credential back: %v", err)
	}
	if project != nil {
		r.ProjectID = *project
	}
	return r
}

// seedCredential installs a user owning one cert credential; both go on cleanup.
func seedCredential(t *testing.T) (userID, credID string) {
	t.Helper()
	userID, credID = uuid.NewString(), uuid.NewString()
	cleanupIdentityRow(t, "credentials", credID)
	cleanupIdentityRow(t, "users", userID)
	mustExecIdentity(t, `INSERT INTO users (id, name, password_hash) VALUES ($1, $2, 'x')`,
		userID, "spec037-cred-"+userID[:8])
	mustExecIdentity(t, `INSERT INTO credentials (id, user_id, type, blob) VALUES ($1, $2, 'cert', 'before')`,
		credID, userID)
	return userID, credID
}

// patchCredential sends body verbatim (nil: no body at all) as caller, admin when admin is set.
func patchCredential(t *testing.T, r http.Handler, credID, caller string, admin bool, body *string) (int, string) {
	t.Helper()
	var req *http.Request
	if body == nil {
		req = httptest.NewRequest(http.MethodPatch, "/v3/credentials/"+credID, nil)
	} else {
		req = httptest.NewRequest(http.MethodPatch, "/v3/credentials/"+credID, strings.NewReader(*body))
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Test-User", caller)
	if admin {
		req.Header.Set("X-Test-Roles", "admin")
	}
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	var env struct {
		Error struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &env)
	return w.Code, env.Error.Message
}

func ptr(s string) *string { return &s }

// A body that cannot be read is no JSON object: keystone's json_body refusal, nothing written.
func TestUpdateCredentialUnreadableBody(t *testing.T) {
	requireIdentityDB(t)
	r := newTokenRouter(testRelease, nil)
	owner, credID := seedCredential(t)
	req := httptest.NewRequest(http.MethodPatch, "/v3/credentials/"+credID, iotest.ErrReader(errors.New("read failed")))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Test-User", owner)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "Expecting to find valid JSON") {
		t.Errorf("unreadable body: %d %s; want 400 Expecting to find valid JSON", w.Code, w.Body.String())
	}
	if got := readCredential(t, credID).Blob; got != "before" {
		t.Errorf("blob = %q; want unchanged", got)
	}
}

func TestUpdateCredentialRefusesAllButBlob(t *testing.T) {
	requireIdentityDB(t)
	const prefix = "Invalid input for field 'credential': "
	cases := []struct {
		label, msg string
		body       *string
	}{
		// keystone's json_body, before the schema
		{"malformed JSON", validJSONMessage, ptr(`{"credential":`)},
		{"an array", validJSONMessage, ptr(`[]`)},
		{"null", validJSONMessage, ptr(`null`)},
		{"a string", validJSONMessage, ptr(`"x"`)},
		// the schema, in its order: credential, its type, blob's type, other keys, blob's presence
		{"an empty object", "'credential' is a required property", ptr(`{}`)},
		{"no body at all", "'credential' is a required property", nil},
		// a mistyped value is quoted as the client sent it, in JSON (research.md R8)
		{"credential a string", prefix + `"x" is not of type 'object'`, ptr(`{"credential":"x"}`)},
		{"credential a list, spacing kept", prefix + "[1, 2] is not of type 'object'", ptr(`{"credential": [1, 2]}`)},
		{"credential null", prefix + "null is not of type 'object'", ptr(`{"credential":null}`)},
		{"blob a number", "Invalid input for field 'credential/blob': 1 is not of type 'string'",
			ptr(`{"credential":{"blob":1}}`)},
		{"blob a number as written", "Invalid input for field 'credential/blob': 1e6 is not of type 'string'",
			ptr(`{"credential":{"blob":1e6}}`)},
		{"blob true", "Invalid input for field 'credential/blob': true is not of type 'string'",
			ptr(`{"credential":{"blob":true}}`)},
		{"blob null", "Invalid input for field 'credential/blob': null is not of type 'string'",
			ptr(`{"credential":{"blob":null}}`)},
		{"blob an object, body order kept", `Invalid input for field 'credential/blob': {"b":1,"a":[2,"x"]} is not of type 'string'`,
			ptr(`{"credential":{"blob":{"b":1,"a":[2,"x"]}}}`)},
		{"blob a number beside another key: the type error wins",
			"Invalid input for field 'credential/blob': 1 is not of type 'string'",
			ptr(`{"credential":{"type":"t","blob":1,"project_id":"p"}}`)},
		{"project_id", prefix + "Additional properties are not allowed ('project_id' was unexpected)",
			ptr(`{"credential":{"blob":"x","project_id":"p"}}`)},
		{"several keys, all named, sorted",
			prefix + "Additional properties are not allowed ('id', 'type', 'user_id' were unexpected)",
			ptr(`{"credential":{"user_id":"u","blob":"x","type":"ec2","id":"i"}}`)},
		{"an unknown key", prefix + "Additional properties are not allowed ('zzz' was unexpected)",
			ptr(`{"credential":{"blob":"x","zzz":1}}`)},
		{"another key and no blob: the key wins",
			prefix + "Additional properties are not allowed ('type' was unexpected)",
			ptr(`{"credential":{"type":"t"}}`)},
		{"no blob", prefix + "'blob' is a required property", ptr(`{"credential":{}}`)},
	}
	for name, rel := range bothReleases(t) {
		t.Run(name, func(t *testing.T) {
			r := newTokenRouter(rel, nil)
			owner, credID := seedCredential(t)
			want := readCredential(t, credID)
			for _, tc := range cases {
				t.Run(tc.label, func(t *testing.T) {
					code, msg := patchCredential(t, r, credID, owner, false, tc.body)
					if code != http.StatusBadRequest || msg != tc.msg {
						t.Errorf("code=%d message=%q; want 400 %q", code, msg, tc.msg)
					}
					if got := readCredential(t, credID); got != want {
						t.Errorf("credential changed to %+v; want %+v (a 400 writes nothing)", got, want)
					}
				})
			}
		})
	}
}

// The body is checked before authorization, as upstream's schema decorator runs before
// enforce_call; after a valid body, today's 404 and 403 answer as before (FR-011).
func TestUpdateCredentialOrderAndSuccess(t *testing.T) {
	requireIdentityDB(t)
	for name, rel := range bothReleases(t) {
		t.Run(name, func(t *testing.T) {
			r := newTokenRouter(rel, nil)
			owner, credID := seedCredential(t)
			stranger := uuid.NewString()

			if code, _ := patchCredential(t, r, credID, stranger, false, ptr(`{"credential":{"blob":"x","type":"t"}}`)); code != http.StatusBadRequest {
				t.Errorf("another user, bad body: code=%d; want 400 (body before authorization)", code)
			}
			if code, _ := patchCredential(t, r, uuid.NewString(), owner, false, ptr(`{"credential":{}}`)); code != http.StatusBadRequest {
				t.Errorf("unknown credential, bad body: code=%d; want 400 (body before existence)", code)
			}
			if code, _ := patchCredential(t, r, credID, stranger, false, ptr(`{"credential":{"blob":"x"}}`)); code != http.StatusForbidden {
				t.Errorf("another user, valid body: code=%d; want 403", code)
			}
			if code, _ := patchCredential(t, r, uuid.NewString(), owner, true, ptr(`{"credential":{"blob":"x"}}`)); code != http.StatusNotFound {
				t.Errorf("unknown credential, valid body: code=%d; want 404", code)
			}
			if got := readCredential(t, credID).Blob; got != "before" {
				t.Fatalf("blob = %q after refusals; want unchanged", got)
			}

			// A valid body: 200 with the updated credential; a key outside credential is ignored.
			code, _ := patchCredential(t, r, credID, owner, false, ptr(`{"credential":{"blob":"after"},"other":1}`))
			if code != http.StatusOK {
				t.Fatalf("valid update: code=%d; want 200", code)
			}
			if got := readCredential(t, credID); got.Blob != "after" || got.Type != "cert" || got.UserID != owner {
				t.Errorf("after the update: %+v; want blob \"after\", type and owner unchanged", got)
			}
		})
	}
}
