package agent

// Regression guard for tool-schema hygiene: a nested object property must not
// carry a double-wrapped obj() — the artifact where a property's schema
// contains stray "properties"/"type" keys that strict upstream validators
// (e.g. GLM behind Anthropic-compatible gateways) reject with a generic
// parameter error on EVERY request carrying that tool.

import (
	"encoding/json"
	"testing"
)

func TestBuiltinToolSchemasNoDoubleWrappedProperties(t *testing.T) {
	for _, seed := range BuiltinToolSeeds() {
		raw, err := json.Marshal(seed.Schema)
		if err != nil {
			t.Fatalf("tool %s schema marshal: %v", seed.Key, err)
		}
		var schema map[string]any
		if err := json.Unmarshal(raw, &schema); err != nil {
			t.Fatalf("tool %s schema parse: %v", seed.Key, err)
		}
		walkObjectSchemas(t, seed.Key, schema, seed.Key)
	}
}

// walkObjectSchemas visits every object schema node and fails when a
// "properties" map contains a key named "properties" or "type" — the signature
// of a double-wrapped obj() (a legal property NAME in theory, but no ARTEX
// tool uses one, so its presence means the wrapper was nested by mistake).
func walkObjectSchemas(t *testing.T, tool string, node any, path string) {
	t.Helper()
	m, ok := node.(map[string]any)
	if !ok {
		return
	}
	if _, isObject := m["type"]; isObject {
		if props, hasProps := m["properties"].(map[string]any); hasProps {
			// A property named "properties" is the obj()-double-wrap signature:
			// the wrapper's own "properties" key landing as a property name.
			// (Properties named "type" are LEGITIMATE here — e.g. list_assets'
			// asset-type filter — and strict gateways accept them.)
			if _, stray := props["properties"]; stray {
				t.Errorf("tool %s: double-wrapped schema artifact at %s.properties: a property named \"properties\" exists — obj() was nested under \"properties\" by mistake", tool, path)
			}
		}
	}
	for k, v := range m {
		switch k {
		case "properties", "items":
			walkObjectSchemas(t, tool, v, path+"."+k)
		}
		if arr, isArr := v.([]any); isArr {
			for _, item := range arr {
				walkObjectSchemas(t, tool, item, path+"."+k+"[]")
			}
		}
	}
}
