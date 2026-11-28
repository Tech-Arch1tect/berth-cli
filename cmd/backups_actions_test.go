package cmd

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
)

type backupActionAPI struct {
	running    int
	operations []map[string]any
}

const backupActionRun = `{"id":"11111111-2222-3333-4444-555555555555","stack_name":"web","started_at":"2026-11-28T09:00:00Z","status":"completed","components":[{"id":"stack-directory","kind":"stack-directory","source_path":"/stacks/web","files_new":1,"files_changed":0,"files_unmodified":2,"bytes_added":1,"bytes_processed":1,"duration_secs":1},{"id":"volume-web_data","kind":"volume","service":"db","volume_name":"web_data","files_new":1,"files_changed":0,"files_unmodified":2,"bytes_added":1,"bytes_processed":1,"duration_secs":1}]}`

func (api *backupActionAPI) handler(t *testing.T) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/servers/1/stacks/web/backups/11111111-2222-3333-4444-555555555555":
			jsonReply(w, `{"success":true,"data":`+backupActionRun+`}`)
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/servers/1/stacks":
			jsonReply(w, fmt.Sprintf(`{"success":true,"data":{"stacks":[{"name":"web","path":"/stacks/web","compose_file":"docker-compose.yml","server_id":1,"server_name":"local","is_healthy":true,"total_containers":2,"running_containers":%d}]}}`, api.running))
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/servers/1/stacks/web/operations":
			body, _ := io.ReadAll(r.Body)
			var request map[string]any
			if err := json.Unmarshal(body, &request); err != nil {
				t.Errorf("operation body %q: %v", body, err)
			}
			api.operations = append(api.operations, request)
			jsonReply(w, `{"success":true,"data":{"operationId":"op-1"}}`)
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
			http.NotFound(w, r)
		}
	}
}

func backupInput(extra map[string]any) map[string]any {
	input := map[string]any{"server-id": "1", "stack": "web", "follow": false}
	for key, value := range extra {
		input[key] = value
	}
	return input
}

func TestBackupsCreateSendsStopModeAndLabel(t *testing.T) {
	for _, test := range []struct {
		name    string
		input   map[string]any
		options string
	}{
		{"defaults", map[string]any{}, "[]"},
		{"pause with label", map[string]any{"stop-mode": "pause", "label": "before upgrade"}, "[--pause --label before upgrade]"},
		{"stop", map[string]any{"stop-mode": "stop"}, "[--stop]"},
	} {
		t.Run(test.name, func(t *testing.T) {
			api := &backupActionAPI{}
			result, err := runMCPToolAgainst(t, "berth_backups_create", api.handler(t), backupInput(test.input))
			if err != nil {
				t.Fatalf("create failed: %v stderr=%q", err, result.Stderr.Text)
			}
			if len(api.operations) != 1 || api.operations[0]["command"] != "create-backup" || fmt.Sprint(api.operations[0]["options"]) != test.options || !strings.Contains(result.Stdout.Text, "Operation started: op-1") {
				t.Fatalf("operations=%v stdout=%q", api.operations, result.Stdout.Text)
			}
		})
	}
}

func TestBackupsCreateRejectsAnUnknownStopMode(t *testing.T) {
	api := &backupActionAPI{}
	result, err := runMCPToolAgainst(t, "berth_backups_create", api.handler(t), backupInput(map[string]any{"stop-mode": "freeze"}))
	if err == nil || len(api.operations) != 0 || !strings.Contains(result.Stderr.Text, `invalid stop-mode "freeze"`) {
		t.Fatalf("err=%v operations=%v stderr=%q", err, api.operations, result.Stderr.Text)
	}
}

func TestBackupsRestorePreviewListsTargetsWithoutStarting(t *testing.T) {
	api := &backupActionAPI{}
	result, err := runMCPToolAgainst(t, "berth_backups_restore", api.handler(t), backupInput(map[string]any{"backup-id": "11111111-2222-3333-4444-555555555555"}))
	if err != nil {
		t.Fatalf("preview failed: %v stderr=%q", err, result.Stderr.Text)
	}
	for _, want := range []string{
		"stack-directory (stack-directory): overwrites /stacks/web",
		"volume-web_data (volume): overwrites volume web_data (service db)",
		"Files created after the backup are deleted",
		"Cancelled.",
	} {
		if !strings.Contains(result.Stdout.Text, want) {
			t.Errorf("preview lacks %q:\n%s", want, result.Stdout.Text)
		}
	}
	if len(api.operations) != 0 {
		t.Fatalf("preview started an operation: %v", api.operations)
	}
}

func TestBackupsRestoreAppliesTheChosenOptions(t *testing.T) {
	api := &backupActionAPI{running: 2}
	result, err := runMCPToolAgainst(t, "berth_backups_restore", api.handler(t), backupInput(map[string]any{
		"backup-id": "11111111-2222-3333-4444-555555555555", "component": []any{"volume-web_data"},
		"stop": true, "keep-extra-files": true, "yes": true,
	}))
	if err != nil {
		t.Fatalf("restore failed: %v stderr=%q", err, result.Stderr.Text)
	}
	if strings.Contains(result.Stdout.Text, "stack-directory (") || !strings.Contains(result.Stdout.Text, "2 running container(s) are stopped") {
		t.Fatalf("preview wrong:\n%s", result.Stdout.Text)
	}
	if len(api.operations) != 1 || api.operations[0]["command"] != "restore-backup" ||
		fmt.Sprint(api.operations[0]["options"]) != "[--backup-id 11111111-2222-3333-4444-555555555555 --component volume-web_data --stop --keep-extra-files]" {
		t.Fatalf("operations=%v", api.operations)
	}
}

func TestBackupsRestoreRefusesBeforeStarting(t *testing.T) {
	for _, test := range []struct {
		name    string
		running int
		extra   map[string]any
		reason  string
	}{
		{"running stack without stop", 1, map[string]any{}, "has 1 running container(s)"},
		{"unknown component", 0, map[string]any{"component": []any{"volume-missing"}}, `has no component "volume-missing"`},
	} {
		t.Run(test.name, func(t *testing.T) {
			api := &backupActionAPI{running: test.running}
			test.extra["backup-id"], test.extra["yes"] = "11111111-2222-3333-4444-555555555555", true
			result, err := runMCPToolAgainst(t, "berth_backups_restore", api.handler(t), backupInput(test.extra))
			if err == nil || len(api.operations) != 0 || !strings.Contains(result.Stderr.Text, test.reason) {
				t.Fatalf("err=%v operations=%v stderr=%q", err, api.operations, result.Stderr.Text)
			}
		})
	}
}
