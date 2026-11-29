package cmd

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
)

type backupManageAPI struct {
	runs    backupActionAPI
	deletes []string
	rebuilt int
}

func (api *backupManageAPI) handler(t *testing.T) http.HandlerFunc {
	runs := api.runs.handler(t)
	const prefix = "/api/v1/servers/1/stacks/web/backups/"
	return func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodDelete && strings.HasPrefix(r.URL.Path, prefix):
			api.deletes = append(api.deletes, strings.TrimPrefix(r.URL.Path, prefix))
			jsonReply(w, `{"success":true,"data":{"message":"Backup deleted"}}`)
		case r.Method == http.MethodPost && r.URL.Path == prefix+"rebuild":
			api.rebuilt++
			jsonReply(w, `{"success":true,"data":{"runs_in_repository":7,"runs_added":2,"output":["added run a","added run b"]}}`)
		case r.Method == http.MethodGet && r.URL.Path == prefix+"unknown":
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusNotFound)
			fmt.Fprint(w, `{"success":false,"data":{},"error":{"code":"not_found","message":"backup not found"}}`)
		default:
			runs(w, r)
		}
	}
}

const knownBackup = "11111111-2222-3333-4444-555555555555"

func TestBackupsDeletePreviewDeletesNothing(t *testing.T) {
	api := &backupManageAPI{}
	result, err := runMCPToolAgainst(t, "berth_backups_delete", api.handler(t), map[string]any{"server-id": "1", "stack": "web", "backup-id": knownBackup})
	if err != nil {
		t.Fatalf("preview failed: %v stderr=%q", err, result.Stderr.Text)
	}
	for _, want := range []string{"Deletes backup " + knownBackup + " of stack web, taken 2026-11-28T09:00:00Z, status completed", "stack-directory (stack-directory): /stacks/web", "volume-web_data (volume): volume web_data (service db)", "cannot be undone"} {
		if !strings.Contains(result.Stdout.Text, want) {
			t.Fatalf("missing %q in %q", want, result.Stdout.Text)
		}
	}
	if len(api.deletes) != 0 {
		t.Fatalf("preview deleted %v", api.deletes)
	}
}

func TestBackupsDeleteAppliesWithYes(t *testing.T) {
	api := &backupManageAPI{}
	result, err := runMCPToolAgainst(t, "berth_backups_delete", api.handler(t), map[string]any{"server-id": "1", "stack": "web", "backup-id": knownBackup, "yes": true})
	if err != nil {
		t.Fatalf("delete failed: %v stderr=%q", err, result.Stderr.Text)
	}
	if fmt.Sprint(api.deletes) != "["+knownBackup+"]" || !strings.Contains(result.Stdout.Text, "Deleted backup "+knownBackup) {
		t.Fatalf("deletes=%v stdout=%q", api.deletes, result.Stdout.Text)
	}
}

func TestBackupsDeleteRefusesAnUnknownBackupBeforeDeleting(t *testing.T) {
	api := &backupManageAPI{}
	result, err := runMCPToolAgainst(t, "berth_backups_delete", api.handler(t), map[string]any{"server-id": "1", "stack": "web", "backup-id": "unknown", "yes": true})
	if err == nil || len(api.deletes) != 0 || !strings.Contains(result.Stderr.Text, "failed to read backup") {
		t.Fatalf("err=%v deletes=%v stderr=%q", err, api.deletes, result.Stderr.Text)
	}
}

func TestBackupsRebuildReportsCounts(t *testing.T) {
	api := &backupManageAPI{}
	result, err := runMCPToolAgainst(t, "berth_backups_rebuild", api.handler(t), map[string]any{"server-id": "1", "stack": "web"})
	if err != nil {
		t.Fatalf("rebuild failed: %v stderr=%q", err, result.Stderr.Text)
	}
	data, _ := result.Data.(map[string]any)
	if api.rebuilt != 1 || fmt.Sprintln(data["runs_in_repository"], data["runs_added"]) != "7 2\n" || fmt.Sprint(data["output"]) != "[added run a added run b]" {
		t.Fatalf("rebuilt=%d data=%v stdout=%q", api.rebuilt, result.Data, result.Stdout.Text)
	}
}
