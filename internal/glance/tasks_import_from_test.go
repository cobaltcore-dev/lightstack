package glance

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"
)

// tasksWithMarker counts the tasks whose input carries marker.
func tasksWithMarker(t *testing.T, marker string) int {
	t.Helper()
	var n int
	if err := testPool.QueryRow(context.Background(),
		`SELECT count(*) FROM image_tasks WHERE input::text LIKE $1`, "%"+marker+"%").Scan(&n); err != nil {
		t.Fatalf("count tasks: %v", err)
	}
	return n
}

// An import task's import_from is held to the same URI rules as web-download, with upstream's
// messages, and a refused one creates no task (SPEC-038 FR-015, FR-022, research R11).
func TestTaskImportFromIsChecked(t *testing.T) {
	requireDB(t)
	r := newGlanceTestRouter(t)
	post := func(input map[string]any, taskType string) (int, string) {
		body, _ := json.Marshal(map[string]any{"type": taskType, "input": input})
		return doReqBody(r, http.MethodPost, "/tasks", string(body), userHdr(seededUserID, "admin"))
	}
	for _, tc := range []struct {
		importFrom any
		msg        string
	}{
		{nil, "Invalid location: "},
		{"", "Invalid location: "},
		{"file:///etc/passwd?%s", "File based imports are not allowed. Please use a non-local source of image data."},
		{"filesystem:///x?%s", "File based imports are not allowed. Please use a non-local source of image data."},
		{"ftp://h/x?%s", "The given uri is not valid. Please specify a valid uri from the following list of supported uri ['http']"},
		{"http://127.0.0.1/x?%s", "URI for legacy import task does not pass filtering: http://127.0.0.1/x?"},
		{"http://0.0.0.0/x?%s", "URI for legacy import task does not pass filtering: http://0.0.0.0/x?"},
	} {
		marker := uuid.NewString()
		input := map[string]any{"image_properties": map[string]any{"marker": marker}}
		if s, ok := tc.importFrom.(string); ok {
			input["import_from"] = strings.Replace(s, "%s", marker, 1)
		}
		code, body := post(input, "import")
		if code != http.StatusBadRequest || !strings.Contains(body, tc.msg) {
			t.Errorf("import_from %v = %d %s; want 400 %q", tc.importFrom, code, body, tc.msg)
		}
		if n := tasksWithMarker(t, marker); n != 0 {
			t.Errorf("import_from %v created %d tasks; want none", tc.importFrom, n)
		}
	}

	marker := uuid.NewString()
	if code, body := post(map[string]any{"import_from": "http://10.0.0.5/x?" + marker}, "import"); code != http.StatusCreated {
		t.Errorf("an allowed import_from = %d %s; want 201", code, body)
	}
	other := uuid.NewString()
	if code, body := post(map[string]any{"anything": other}, "other"); code != http.StatusCreated {
		t.Errorf("a task of another type = %d %s; want today's 201", code, body)
	}
	_, _ = testPool.Exec(context.Background(), `DELETE FROM image_tasks WHERE input::text LIKE $1 OR input::text LIKE $2`,
		"%"+marker+"%", "%"+other+"%")
}
