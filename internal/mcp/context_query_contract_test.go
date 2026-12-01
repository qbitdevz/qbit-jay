package mcp

import (
	"fmt"
	"slices"
	"strings"
	"testing"
)

// removeApprovedContextQueryDelta asserts only the optional string `query`
// added to mem_context by Phase 1 M3, then removes it from the observed schema
// for the unchanged v1 ratchet (same pattern as removeApprovedOlderHistoryDelta).
func removeApprovedContextQueryDelta(live map[string]mcpToolSchema) error {
	tool, ok := live["mem_context"]
	if !ok {
		return fmt.Errorf("mem_context is missing")
	}
	field, ok := tool.Properties["query"]
	if !ok || !slices.Equal(field.Types, []string{"string"}) || len(field.Properties) != 0 || len(field.Required) != 0 || field.Items != nil || len(field.Enum) != 0 || !field.Additional {
		return fmt.Errorf("mem_context query must retain the approved string schema: %#v", field)
	}
	if slices.Contains(tool.Required, "query") {
		return fmt.Errorf("mem_context query must be optional")
	}
	delete(tool.Properties, "query")
	live["mem_context"] = tool
	return nil
}

func TestApprovedContextQueryDelta(t *testing.T) {
	for _, tc := range []struct{ name, change, want string }{
		{"approved optional string", "", ""},
		{"missing", "missing", "approved string schema"},
		{"different type", "type", "approved string schema"},
		{"required", "required", "must be optional"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			live := map[string]mcpToolSchema{"mem_context": mustNormalize(t, `{"type":"object","properties":{"project":{"type":"string"}},"additionalProperties":false}`)}
			live["mem_context"].Properties["query"] = mcpToolSchema{Types: []string{"string"}, Additional: true}
			switch tc.change {
			case "missing":
				delete(live["mem_context"].Properties, "query")
			case "type":
				live["mem_context"].Properties["query"] = mcpToolSchema{Types: []string{"number"}, Additional: true}
			case "required":
				tool := live["mem_context"]
				tool.Required = []string{"query"}
				live["mem_context"] = tool
			}
			err := removeApprovedContextQueryDelta(live)
			if tc.want == "" && err != nil || tc.want != "" && (err == nil || !strings.Contains(err.Error(), tc.want)) {
				t.Fatalf("error = %v, want %q", err, tc.want)
			}
			if tc.want == "" {
				if _, still := live["mem_context"].Properties["query"]; still || len(live["mem_context"].Properties) != 1 {
					t.Fatalf("query must be removed and project kept: %#v", live["mem_context"].Properties)
				}
			}
		})
	}
}
