// SPDX-License-Identifier: MIT

package hud

import (
	"encoding/json"
	"os"
	"reflect"
	"strings"
	"testing"
)

func TestHUDCostSummaryMatchesCanonicalSchemaAndTS(t *testing.T) {
	raw, err := os.ReadFile("../schemas/hud-cost-v1.json")
	if err != nil {
		t.Fatalf("read schema: %v", err)
	}
	var schema struct {
		Properties map[string]json.RawMessage `json:"properties"`
	}
	if err := json.Unmarshal(raw, &schema); err != nil {
		t.Fatalf("parse schema: %v", err)
	}
	typ := reflect.TypeOf(HUDCostSummary{})
	goFields := make(map[string]bool, typ.NumField())
	for i := 0; i < typ.NumField(); i++ {
		tag := strings.Split(typ.Field(i).Tag.Get("json"), ",")[0]
		if tag == "" || tag == "-" {
			continue
		}
		goFields[tag] = true
		if _, ok := schema.Properties[tag]; !ok {
			t.Errorf("Go HUDCostSummary field %q missing from schemas/hud-cost-v1.json", tag)
		}
	}
	for prop := range schema.Properties {
		if !goFields[prop] {
			t.Errorf("schema property %q missing from Go HUDCostSummary", prop)
		}
	}

	tsRaw, err := os.ReadFile("../ui/react/index.d.ts")
	if err != nil {
		t.Fatalf("read index.d.ts: %v", err)
	}
	ts := string(tsRaw)
	for prop := range schema.Properties {
		if !strings.Contains(ts, prop) {
			t.Errorf("schema property %q missing from ui/react/index.d.ts", prop)
		}
	}
}
