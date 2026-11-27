package cmd

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
)

var stubServerVersion string

func withServerVersion(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/version" {
			next.ServeHTTP(w, r)
			return
		}
		version := stubServerVersion
		if version == "" {
			version = builtForVersion()
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprintf(w, `{"success":true,"data":{"version":%q}}`, version)
	})
}

func TestCompareServerVersion(t *testing.T) {
	for _, test := range []struct {
		builtFor, server string
		refused, warned  bool
	}{
		{"v0.5.5", "v0.5.5", false, false},
		{"v0.5.5", "v0.5.6", true, false},
		{"v0.5.6", "v0.5.5", true, false},
		{"v0.5.5", "dev", false, true},
		{"v0.5.5", "dev-abc1234", false, true},
		{"v0.5.6-0.20261127120000-abcdef123456", "v0.5.6", false, true},
		{"", "v0.5.6", false, true},
	} {
		warning, err := compareServerVersion(test.builtFor, test.server)
		if (err != nil) != test.refused || (warning != "") != test.warned {
			t.Errorf("builtFor=%q server=%q: err=%v warning=%q", test.builtFor, test.server, err, warning)
		}
	}
}

func TestToolsWarnWhenTheServerVersionIsUntagged(t *testing.T) {
	stubServerVersion = "dev"
	t.Cleanup(func() { stubServerVersion = "" })
	result, err := runMCPToolAgainst(t, "berth_stack_permissions", func(w http.ResponseWriter, r *http.Request) {
		jsonReply(w, `{"success":true,"data":{"permissions":["stacks.read"]}}`)
	}, map[string]any{"server-id": "1", "stack": "web"})
	if err != nil || !strings.Contains(result.Stderr.Text, "cannot check compatibility") {
		t.Fatalf("untagged server not warned: err=%v stderr=%q", err, result.Stderr.Text)
	}
}

func TestVersionOverrideIsNotOfferedToMCP(t *testing.T) {
	commands, err := collectMCPCommands(rootCmd)
	if err != nil {
		t.Fatal(err)
	}
	for _, command := range commands {
		if _, offered := command.tool.InputSchema.(map[string]any)["properties"].(map[string]any)["ignore-version-mismatch"]; offered {
			t.Fatalf("%s offers ignore-version-mismatch", command.tool.Name)
		}
	}
}
