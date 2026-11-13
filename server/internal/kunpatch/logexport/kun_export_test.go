package logexport

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestKunLogRedaction(t *testing.T) {
	input := map[string]any{"metadata": "synthetic-opaque-value", "entries": []any{map[string]any{"content": "Bearer artificial-token123", "input": map[string]any{"password": "unstructured-value", "api_key": "another-unstructured-value", "tokens": 123}, "output": "sk-abcdefghijklmnopqrstuvwxyz123456"}}, "error": "synthetic-opaque-value"}
	result, err := Marshal(input, []map[string]string{{"MY_SECRET": "synthetic-opaque-value"}})
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{"synthetic-opaque-value", "artificial-token123", "unstructured-value", "another-unstructured-value", "sk-abcdefghijklmnopqrstuvwxyz123456"} {
		if strings.Contains(string(result), secret) {
			t.Errorf("secret leaked: %q", secret)
		}
	}
	var decoded map[string]any
	if err := json.Unmarshal(result, &decoded); err != nil {
		t.Fatal(err)
	}
	value := decoded["entries"].([]any)[0].(map[string]any)["input"].(map[string]any)["tokens"]
	if value != float64(123) {
		t.Fatalf("usage changed: %v", value)
	}
}

func TestKunLogRedactionPreservesAllAgentValues(t *testing.T) {
	result, err := Marshal(map[string]any{"content": "opaque-first opaque-second"}, []map[string]string{{"API_KEY": "opaque-first"}, {"API_KEY": "opaque-second"}})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(result), "opaque-first") || strings.Contains(string(result), "opaque-second") {
		t.Fatal("one agent's value escaped redaction")
	}
}

func TestKunLogRedactionHandlesEscapingAndDepth(t *testing.T) {
	secret := "fake\"quoted\nvalue"
	value := any(map[string]any{"content": secret})
	for i := 0; i < 40; i++ {
		value = map[string]any{"nested": value}
	}
	result, err := Marshal(map[string]any{"nested": value, "content": secret}, []map[string]string{{"PASSWORD": secret}})
	if err != nil {
		t.Fatal(err)
	}
	if !json.Valid(result) || strings.Contains(string(result), "quoted") || !strings.Contains(string(result), "DEPTH LIMIT") {
		t.Fatal("invalid or unredacted output")
	}
}
