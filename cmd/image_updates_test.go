package cmd

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
)

const imageUpdateFixture = `{"id":3,"server_id":7,"stack_name":"web","container_name":"web-app-1","current_image_name":"nginx:1.25","current_repo_digest":"sha256:old","latest_repo_digest":"sha256:new","update_available":true,"last_checked_at":"2026-11-27T09:00:00Z","check_error":"","created_at":"2026-11-01T00:00:00Z","updated_at":"2026-11-27T09:00:00Z"}`

func TestImageUpdatesListsEveryServerOrOne(t *testing.T) {
	for _, test := range []struct {
		name  string
		input map[string]any
		path  string
	}{
		{"every server", map[string]any{}, "/api/v1/image-updates"},
		{"one server", map[string]any{"server-id": "7"}, "/api/v1/servers/7/image-updates"},
	} {
		t.Run(test.name, func(t *testing.T) {
			var requested string
			result, err := runMCPToolAgainst(t, "berth_image_updates", func(w http.ResponseWriter, r *http.Request) {
				requested = r.URL.Path
				w.Header().Set("Content-Type", "application/json")
				fmt.Fprintf(w, `{"success":true,"data":{"updates":[%s]}}`, imageUpdateFixture)
			}, test.input)
			if err != nil {
				t.Fatalf("listing failed: %v stderr=%q", err, result.Stderr.Text)
			}
			if requested != test.path {
				t.Fatalf("requested %s, want %s", requested, test.path)
			}
			updates, _ := result.Data.([]any)
			if len(updates) != 1 {
				t.Fatalf("data = %#v", result.Data)
			}
			update := updates[0].(map[string]any)
			if update["stack_name"] != "web" || update["container_name"] != "web-app-1" || update["current_image_name"] != "nginx:1.25" || update["last_checked_at"] != "2026-11-27T09:00:00Z" {
				t.Fatalf("update fields lost: %#v", update)
			}
		})
	}
}

func TestImageUpdatesReportsNoneAsAnEmptyList(t *testing.T) {
	result, err := runMCPToolAgainst(t, "berth_image_updates", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"success":true,"data":{"updates":null}}`)
	}, map[string]any{})
	if err != nil {
		t.Fatalf("listing failed: %v", err)
	}
	if updates, ok := result.Data.([]any); !ok || len(updates) != 0 {
		t.Fatalf("empty result not an empty list: %#v", result.Data)
	}
}

func TestImageUpdatesReportsTheServerReason(t *testing.T) {
	result, err := runMCPToolAgainst(t, "berth_image_updates", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusForbidden)
		fmt.Fprint(w, `{"success":false,"data":{},"error":{"code":"forbidden","message":"insufficient permissions"}}`)
	}, map[string]any{"server-id": "7"})
	if err == nil || !strings.Contains(result.Stderr.Text, "insufficient permissions") || result.Data != nil {
		t.Fatalf("server reason missing: err=%v stderr=%q", err, result.Stderr.Text)
	}
}
