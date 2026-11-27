package cmd

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
)

const backupRunFixture = `{"id":"run-1","stack_name":"web","started_at":"2026-11-27T09:00:00Z","finished_at":"2026-11-27T09:01:00Z","status":"completed","verified":true,"repo_size_bytes":9007199254740993,"components":[{"id":"volume-data","kind":"volume","service":"db","volume_name":"web_data","files_new":2,"files_changed":1,"files_unmodified":5,"bytes_added":10,"bytes_processed":20,"duration_secs":1.5,"error":"partial read"}],"skipped":[{"kind":"bind","service":"app","target":"/run/docker.sock","reason":"socket"}]}`

func TestBackupsListPagesAndKeepsRunFields(t *testing.T) {
	var path, query string
	result, err := runMCPToolAgainst(t, "berth_backups_list", func(w http.ResponseWriter, r *http.Request) {
		path, query = r.URL.Path, r.URL.RawQuery
		jsonReply(w, `{"success":true,"data":{"enabled":true,"configured":false,"total":41,"runs":[{"id":"run-1","stack_name":"web","started_at":"2026-11-27T09:00:00Z","status":"failed","size_bytes":9007199254740993,"added_bytes":3,"component_count":2,"components_with_errors":1}]}}`)
	}, map[string]any{"server-id": "1", "stack": "web", "limit": float64(5), "offset": float64(10)})
	if err != nil {
		t.Fatalf("list failed: %v stderr=%q", err, result.Stderr.Text)
	}
	if path != "/api/v1/servers/1/stacks/web/backups" || !strings.Contains(query, "limit=5") || !strings.Contains(query, "offset=10") {
		t.Fatalf("request = %s?%s", path, query)
	}
	data := result.Data.(map[string]any)
	run := data["runs"].([]any)[0].(map[string]any)
	if fmt.Sprintln(data["total"], data["configured"], run["status"], run["size_bytes"], run["components_with_errors"]) != "41 false failed 9007199254740993 1\n" {
		t.Fatalf("list data = %#v", data)
	}
}

func TestBackupsListRejectsAnOutOfRangeLimitBeforeAnyRequest(t *testing.T) {
	requests := 0
	result, err := runMCPToolAgainst(t, "berth_backups_list", func(w http.ResponseWriter, r *http.Request) {
		requests++
	}, map[string]any{"server-id": "1", "stack": "web", "limit": float64(500)})
	if err == nil || requests != 0 || !strings.Contains(result.Stderr.Text, "limit must be between 1 and 100") {
		t.Fatalf("limit 500 accepted: err=%v requests=%d stderr=%q", err, requests, result.Stderr.Text)
	}
}

func TestBackupsShowKeepsComponentsAndSkippedMounts(t *testing.T) {
	var path string
	result, err := runMCPToolAgainst(t, "berth_backups_show", func(w http.ResponseWriter, r *http.Request) {
		path = r.URL.Path
		jsonReply(w, `{"success":true,"data":`+backupRunFixture+`}`)
	}, map[string]any{"server-id": "1", "stack": "web", "backup-id": "run-1"})
	if err != nil {
		t.Fatalf("show failed: %v stderr=%q", err, result.Stderr.Text)
	}
	if path != "/api/v1/servers/1/stacks/web/backups/run-1" {
		t.Fatalf("requested %s", path)
	}
	data := result.Data.(map[string]any)
	component := data["components"].([]any)[0].(map[string]any)
	skipped := data["skipped"].([]any)[0].(map[string]any)
	if fmt.Sprintln(data["repo_size_bytes"], component["id"], component["volume_name"], component["error"], skipped["reason"]) != "9007199254740993 volume-data web_data partial read socket\n" {
		t.Fatalf("show data = %#v", data)
	}
}

func TestBackupsFilesSendsComponentAndPath(t *testing.T) {
	for _, test := range []struct {
		name  string
		input map[string]any
		path  string
	}{
		{"component root", map[string]any{}, ""},
		{"subdirectory", map[string]any{"path": "data/sub"}, "data/sub"},
	} {
		t.Run(test.name, func(t *testing.T) {
			var component, path string
			var hasPath bool
			test.input["server-id"], test.input["stack"], test.input["backup-id"], test.input["component"] = "1", "web", "run-1", "volume-data"
			result, err := runMCPToolAgainst(t, "berth_backups_files", func(w http.ResponseWriter, r *http.Request) {
				component = r.URL.Query().Get("component")
				path, hasPath = r.URL.Query().Get("path"), r.URL.Query().Has("path")
				jsonReply(w, `{"success":true,"data":{"path":"data/sub","entries":[{"name":"a.db","type":"file","size":42,"mtime":"2026-11-27T09:00:00Z"}]}}`)
			}, test.input)
			if err != nil {
				t.Fatalf("files failed: %v stderr=%q", err, result.Stderr.Text)
			}
			if component != "volume-data" || path != test.path || hasPath != (test.path != "") {
				t.Fatalf("component=%q path=%q present=%v", component, path, hasPath)
			}
			entry := result.Data.(map[string]any)["entries"].([]any)[0].(map[string]any)
			if fmt.Sprintln(entry["name"], entry["type"], entry["size"]) != "a.db file 42\n" {
				t.Fatalf("entry = %#v", entry)
			}
		})
	}
}

func TestBackupsCoverageKeepsServerErrorsAndStackState(t *testing.T) {
	result, err := runMCPToolAgainst(t, "berth_backups_coverage", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/backups" {
			http.NotFound(w, r)
			return
		}
		jsonReply(w, `{"success":true,"data":{"servers":[{"server_id":1,"server_name":"a","enabled":true,"configured":true,"stacks":[{"stack_name":"gone","stack_exists":false,"run_count":3}]},{"server_id":2,"server_name":"b","enabled":false,"configured":false,"error":"agent unreachable","stacks":[]}]}}`)
	}, map[string]any{})
	if err != nil {
		t.Fatalf("coverage failed: %v stderr=%q", err, result.Stderr.Text)
	}
	servers := result.Data.(map[string]any)["servers"].([]any)
	stack := servers[0].(map[string]any)["stacks"].([]any)[0].(map[string]any)
	if stack["stack_exists"] != false || fmt.Sprint(stack["run_count"]) != "3" || servers[1].(map[string]any)["error"] != "agent unreachable" {
		t.Fatalf("coverage = %#v", servers)
	}
}

func TestBackupsShowReportsTheServerReason(t *testing.T) {
	result, err := runMCPToolAgainst(t, "berth_backups_show", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusForbidden)
		fmt.Fprint(w, `{"success":false,"data":{},"error":{"code":"forbidden","message":"backups.read required"}}`)
	}, map[string]any{"server-id": "1", "stack": "web", "backup-id": "run-1"})
	if err == nil || result.Data != nil || !strings.Contains(result.Stderr.Text, "backups.read required") {
		t.Fatalf("server reason missing: err=%v stderr=%q", err, result.Stderr.Text)
	}
}
