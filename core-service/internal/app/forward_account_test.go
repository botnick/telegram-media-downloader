package app

import "testing"

func TestForwardUsesTheOnlyConnectedAccount(t *testing.T) {
	accounts := func(ids ...string) []any {
		list := make([]any, 0, len(ids))
		for _, id := range ids {
			list = append(list, map[string]any{"id": id})
		}
		return list
	}
	group := func(extra map[string]any) []any {
		g := map[string]any{"id": "-1000000000123", "name": "Source"}
		for k, v := range extra {
			g[k] = v
		}
		return []any{g}
	}
	cases := []struct {
		name string
		cfg  map[string]any
		want string
	}{
		{"one account, nothing chosen", map[string]any{"accounts": accounts("acct1"), "groups": group(nil)}, "acct1"},
		{"one account, group not configured", map[string]any{"accounts": accounts("acct1")}, "acct1"},
		{"two accounts, nothing chosen", map[string]any{"accounts": accounts("acct1", "acct2"), "groups": group(nil)}, ""},
		{"two accounts, forward account chosen", map[string]any{"accounts": accounts("acct1", "acct2"), "groups": group(map[string]any{"forwardAccount": "acct2"})}, "acct2"},
		{"no accounts", map[string]any{"groups": group(nil)}, ""},
	}
	for _, tc := range cases {
		if _, got := manualForwardSettings(tc.cfg, "-1000000000123", "-1000000000456", ""); got != tc.want {
			t.Errorf("%s: account = %q, want %q", tc.name, got, tc.want)
		}
	}
	if _, id, _ := forwardSettings(map[string]any{"accounts": accounts("acct1"), "groups": group(map[string]any{"autoForward": map[string]any{"enabled": true}})}, "-1000000000123"); id != "acct1" {
		t.Errorf("auto-forward account = %q, want acct1", id)
	}
}
