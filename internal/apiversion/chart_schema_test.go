package apiversion_test

import (
	"encoding/json"
	"os"
	"reflect"
	"testing"

	"github.com/cobaltcore-dev/lightstack/internal/apiversion"
)

// TestChartSchemaNamesTheSettingsValues keeps the chart's apiVersion enum equal to the values the
// binary accepts (SPEC-036 FR-015). The schema is JSON and cannot import Names(); this test is what
// stops the two from drifting.
func TestChartSchemaNamesTheSettingsValues(t *testing.T) {
	raw, err := os.ReadFile("../../charts/lightstack/values.schema.json")
	if err != nil {
		t.Fatal(err)
	}
	var schema struct {
		Properties struct {
			APIVersion struct {
				Enum    []string `json:"enum"`
				Default string   `json:"default"`
			} `json:"apiVersion"`
		} `json:"properties"`
	}
	if err := json.Unmarshal(raw, &schema); err != nil {
		t.Fatal(err)
	}
	if got, want := schema.Properties.APIVersion.Enum, apiversion.Names(); !reflect.DeepEqual(got, want) {
		t.Errorf("values.schema.json apiVersion enum = %v; want apiversion.Names() = %v", got, want)
	}
	if got := schema.Properties.APIVersion.Default; got != apiversion.Actual {
		t.Errorf("values.schema.json apiVersion default = %q; want %q", got, apiversion.Actual)
	}
}
