package cmd

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
)

type fileTreeAPI struct {
	writes []string
}

var fileTree = map[string]string{
	"/":     `[{"name":"docker-compose.yml","path":"docker-compose.yml","size":48,"mode":"644","is_directory":false,"mod_time":"2026-11-28T09:00:00Z","owner_id":0,"group_id":0},{"name":"data","path":"data","size":4096,"mode":"755","is_directory":true,"mod_time":"2026-11-28T09:00:00Z","owner_id":1000,"group_id":1000}]`,
	"/data": `[{"name":"keep.txt","path":"data/keep.txt","size":3,"mode":"600","is_directory":false,"mod_time":"2026-11-28T09:00:00Z"},{"name":"logs","path":"data/logs","size":4096,"mode":"755","is_directory":true,"mod_time":"2026-11-28T09:00:00Z"}]`,
}

func (api *fileTreeAPI) handler(t *testing.T) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		const prefix = "/api/v1/servers/1/stacks/web/files"
		switch {
		case r.Method == http.MethodGet && r.URL.Path == prefix:
			dir := "/" + strings.Trim(r.URL.Query().Get("filePath"), "/")
			entries, ok := fileTree[dir]
			if !ok {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusBadRequest)
				fmt.Fprint(w, `{"success":false,"data":{},"error":{"code":"bad_request","message":"agent rejected the file request: path not found"}}`)
				return
			}
			jsonReply(w, `{"success":true,"data":{"path":"`+dir+`","entries":`+entries+`}}`)
		case r.Method == http.MethodGet && r.URL.Path == prefix+"/stats":
			jsonReply(w, `{"success":true,"data":{"path":"`+r.URL.Query().Get("filePath")+`","most_common_owner":1000,"most_common_group":1000,"most_common_mode":"644","owner_name":"app","group_name":"app"}}`)
		case strings.HasPrefix(r.URL.Path, prefix+"/"):
			body, _ := io.ReadAll(r.Body)
			var decoded map[string]any
			if err := json.Unmarshal(body, &decoded); err != nil {
				t.Errorf("body %q: %v", body, err)
			}
			encoded, _ := json.Marshal(decoded)
			api.writes = append(api.writes, r.Method+" "+strings.TrimPrefix(r.URL.Path, prefix+"/")+" "+string(encoded))
			jsonReply(w, `{"success":true,"data":{"message":"success"}}`)
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
			http.NotFound(w, r)
		}
	}
}

func filesInput(extra map[string]any) map[string]any {
	input := map[string]any{"server-id": "1", "stack": "web"}
	for key, value := range extra {
		input[key] = value
	}
	return input
}

func TestFilesDeletePreviewListsDirectoryContentsWithoutDeleting(t *testing.T) {
	api := &fileTreeAPI{}
	result, err := runMCPToolAgainst(t, "berth_files_delete", api.handler(t), filesInput(map[string]any{"path": "data"}))
	if err != nil {
		t.Fatalf("preview failed: %v stderr=%q", err, result.Stderr.Text)
	}
	for _, want := range []string{"Deletes directory data and everything beneath it. It directly contains 2 entries:", "keep.txt (file, 3 bytes)", "logs (directory)", "Cancelled."} {
		if !strings.Contains(result.Stdout.Text, want) {
			t.Errorf("preview lacks %q:\n%s", want, result.Stdout.Text)
		}
	}
	if len(api.writes) != 0 {
		t.Fatalf("preview wrote: %v", api.writes)
	}
}

func TestFilesDeleteAppliesWithYes(t *testing.T) {
	api := &fileTreeAPI{}
	result, err := runMCPToolAgainst(t, "berth_files_delete", api.handler(t), filesInput(map[string]any{"path": "docker-compose.yml", "yes": true}))
	if err != nil {
		t.Fatalf("delete failed: %v stderr=%q", err, result.Stderr.Text)
	}
	if fmt.Sprint(api.writes) != `[DELETE delete {"path":"docker-compose.yml"}]` {
		t.Fatalf("writes=%v", api.writes)
	}
}

func TestFilesRefuseTheStackDirectoryBeforeAnyRequest(t *testing.T) {
	for _, test := range []struct {
		tool  string
		input map[string]any
	}{
		{"berth_files_delete", map[string]any{"path": "/"}},
		{"berth_files_delete", map[string]any{"path": "data/.."}},
		{"berth_files_rename", map[string]any{"from": ".", "to": "moved"}},
		{"berth_files_copy", map[string]any{"from": "/", "to": "copied"}},
		{"berth_files_chmod", map[string]any{"path": "/", "mode": "700", "recursive": true}},
		{"berth_files_chown", map[string]any{"path": "./", "owner-id": float64(0), "recursive": true}},
	} {
		t.Run(test.tool+fmt.Sprint(test.input), func(t *testing.T) {
			requests := 0
			test.input["yes"] = true
			result, err := runMCPToolAgainst(t, test.tool, func(w http.ResponseWriter, r *http.Request) {
				requests++
			}, filesInput(test.input))
			if err == nil || requests != 0 || !strings.Contains(result.Stderr.Text, "stack directory itself cannot be the target") {
				t.Fatalf("err=%v requests=%d stderr=%q", err, requests, result.Stderr.Text)
			}
		})
	}
}

func TestFilesMoveAndCopyRefuseMissingSourcesAndExistingTargets(t *testing.T) {
	for _, test := range []struct {
		tool, from, to, reason string
	}{
		{"berth_files_rename", "missing.txt", "new.txt", "missing.txt does not exist"},
		{"berth_files_rename", "docker-compose.yml", "data", "data already exists"},
		{"berth_files_copy", "data/keep.txt", "data/logs", "data/logs already exists"},
	} {
		t.Run(test.tool+" "+test.from+" "+test.to, func(t *testing.T) {
			api := &fileTreeAPI{}
			result, err := runMCPToolAgainst(t, test.tool, api.handler(t), filesInput(map[string]any{"from": test.from, "to": test.to, "yes": true}))
			if err == nil || len(api.writes) != 0 || !strings.Contains(result.Stderr.Text, test.reason) {
				t.Fatalf("err=%v writes=%v stderr=%q", err, api.writes, result.Stderr.Text)
			}
		})
	}
}

func TestFilesActionsSendTheRequestedChange(t *testing.T) {
	for _, test := range []struct {
		tool  string
		input map[string]any
		write string
	}{
		{"berth_files_mkdir", map[string]any{"path": "data/new"}, `POST mkdir {"path":"data/new"}`},
		{"berth_files_rename", map[string]any{"from": "data/keep.txt", "to": "data/kept.txt"}, `POST rename {"new_path":"data/kept.txt","old_path":"data/keep.txt"}`},
		{"berth_files_copy", map[string]any{"from": "data", "to": "data-copy"}, `POST copy {"source_path":"data","target_path":"data-copy"}`},
		{"berth_files_chmod", map[string]any{"path": "data", "mode": "750", "recursive": true}, `POST chmod {"mode":"750","path":"data","recursive":true}`},
		{"berth_files_chmod", map[string]any{"path": "/", "mode": "755"}, `POST chmod {"mode":"755","path":"/","recursive":false}`},
		{"berth_files_chown", map[string]any{"path": "data/keep.txt", "group-id": float64(33)}, `POST chown {"group_id":33,"path":"data/keep.txt","recursive":false}`},
	} {
		t.Run(test.tool+" "+test.write, func(t *testing.T) {
			api := &fileTreeAPI{}
			test.input["yes"] = true
			result, err := runMCPToolAgainst(t, test.tool, api.handler(t), filesInput(test.input))
			if err != nil {
				t.Fatalf("%s failed: %v stderr=%q", test.tool, err, result.Stderr.Text)
			}
			if len(api.writes) != 1 || api.writes[0] != test.write {
				t.Fatalf("writes=%v want %s", api.writes, test.write)
			}
		})
	}
}

func TestFilesChmodAndChownValidateBeforeAnyRequest(t *testing.T) {
	for _, test := range []struct {
		tool, reason string
		input        map[string]any
	}{
		{"berth_files_chmod", `invalid mode "rwx"`, map[string]any{"path": "data", "mode": "rwx"}},
		{"berth_files_chmod", `invalid mode "17777"`, map[string]any{"path": "data", "mode": "17777"}},
		{"berth_files_chown", "give owner-id and/or group-id", map[string]any{"path": "data"}},
	} {
		t.Run(test.reason, func(t *testing.T) {
			requests := 0
			result, err := runMCPToolAgainst(t, test.tool, func(w http.ResponseWriter, r *http.Request) {
				requests++
			}, filesInput(test.input))
			if err == nil || requests != 0 || !strings.Contains(result.Stderr.Text, test.reason) {
				t.Fatalf("err=%v requests=%d stderr=%q", err, requests, result.Stderr.Text)
			}
		})
	}
}

func TestFilesStatsReportsTheMostCommonOwnership(t *testing.T) {
	api := &fileTreeAPI{}
	result, err := runMCPToolAgainst(t, "berth_files_stats", api.handler(t), filesInput(map[string]any{"path": "data"}))
	if err != nil {
		t.Fatalf("stats failed: %v stderr=%q", err, result.Stderr.Text)
	}
	stats := result.Data.(map[string]any)
	if fmt.Sprintln(stats["path"], stats["most_common_owner"], stats["most_common_mode"], stats["owner_name"]) != "data 1000 644 app\n" {
		t.Fatalf("stats=%#v", stats)
	}
}
