package handler

import (
	"strings"
	"testing"
)

func TestKunBlockValidation(t *testing.T) {
	for _, tc := range []struct {
		kind, action string
		valid        bool
	}{{"permission", "Grant access", true}, {"decision", "Choose a branch", true}, {"unknown", "Fix", false}, {"capacity", " ", false}, {"external", strings.Repeat("界", 81), false}} {
		if err := kunBlockValidation(tc.kind, tc.action); (err == nil) != tc.valid {
			t.Errorf("%+v: %v", tc, err)
		}
	}
}
