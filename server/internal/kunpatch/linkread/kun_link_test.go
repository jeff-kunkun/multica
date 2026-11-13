package linkread

import "testing"

func TestKunLinkParse(t *testing.T) {
	for _, raw := range []string{"https://example.test/team/issues/ABC-1", "https://example.test/zh/team/issues/ABC-1?tab=comments#latest", "/team/issues/ABC-1", "team/issues/ABC-1"} {
		got, err := Parse(raw)
		if err != nil || got != (Link{"team", "ABC-1"}) {
			t.Errorf("%s: %+v %v", raw, got, err)
		}
	}
	for _, raw := range []string{"", "ABC-1", "https://example.test/issues/ABC-1", "https://example.test/team/issues/", "file:///team/issues/ABC-1", "https://user:password@example.test/team/issues/ABC-1", "/team/issues/ABC-1/comments", "https:///team/issues/ABC-1", "/team/issues/.."} {
		if _, err := Parse(raw); err == nil {
			t.Errorf("accepted %q", raw)
		}
	}
}
