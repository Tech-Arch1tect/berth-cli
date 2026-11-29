package cmd

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
)

type archiveAPI struct {
	files      fileTreeAPI
	operations []map[string]any
}

func (api *archiveAPI) handler(t *testing.T) http.HandlerFunc {
	files := api.files.handler(t)
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == "/api/v1/servers/1/stacks/web/operations" {
			body, _ := io.ReadAll(r.Body)
			var request map[string]any
			if err := json.Unmarshal(body, &request); err != nil {
				t.Errorf("operation body %q: %v", body, err)
			}
			api.operations = append(api.operations, request)
			jsonReply(w, `{"success":true,"data":{"operationId":"op-1"}}`)
			return
		}
		files(w, r)
	}
}

func archiveInput(extra map[string]any) map[string]any {
	input := filesInput(extra)
	input["follow"] = false
	return input
}

func TestFilesArchiveSendsTheChosenOptions(t *testing.T) {
	for _, test := range []struct {
		name    string
		input   map[string]any
		options string
	}{
		{"defaults", map[string]any{"path": "out.zip"}, "[--format zip --output out.zip]"},
		{"tar is uncompressed unless asked", map[string]any{"path": "out.tar", "format": "tar"}, "[--format tar --output out.tar --compression none]"},
		{"includes and excludes", map[string]any{"path": "out.tar", "format": "tar", "compression": "gzip", "include": []any{"data", "docker-compose.yml"}, "exclude": []any{"*.log"}}, "[--format tar --output out.tar --compression gzip --include data --include docker-compose.yml --exclude *.log]"},
	} {
		t.Run(test.name, func(t *testing.T) {
			api := &archiveAPI{}
			result, err := runMCPToolAgainst(t, "berth_files_archive", api.handler(t), archiveInput(test.input))
			if err != nil {
				t.Fatalf("archive failed: %v stderr=%q", err, result.Stderr.Text)
			}
			if len(api.operations) != 1 || api.operations[0]["command"] != "create-archive" || fmt.Sprint(api.operations[0]["options"]) != test.options {
				t.Fatalf("operations=%v", api.operations)
			}
		})
	}
}

func TestFilesArchiveRefusesBeforeStarting(t *testing.T) {
	for _, test := range []struct {
		name, message string
		input         map[string]any
	}{
		{"existing output", "docker-compose.yml already exists", map[string]any{"path": "docker-compose.yml"}},
		{"missing include", "missing does not exist", map[string]any{"path": "out.zip", "include": []any{"missing"}}},
		{"compression with zip", "applies to the tar format only", map[string]any{"path": "out.zip", "compression": "gzip"}},
		{"unknown format", `invalid format "rar"`, map[string]any{"path": "out.rar", "format": "rar"}},
		{"stack root as output", "stack directory itself", map[string]any{"path": "/"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			api := &archiveAPI{}
			result, err := runMCPToolAgainst(t, "berth_files_archive", api.handler(t), archiveInput(test.input))
			if err == nil || len(api.operations) != 0 || !strings.Contains(result.Stderr.Text, test.message) {
				t.Fatalf("err=%v operations=%v stderr=%q", err, api.operations, result.Stderr.Text)
			}
		})
	}
}

func TestFilesExtractPreviewStartsNothing(t *testing.T) {
	api := &archiveAPI{}
	result, err := runMCPToolAgainst(t, "berth_files_extract", api.handler(t), archiveInput(map[string]any{"archive": "data/keep.txt", "destination": "unpacked", "create-dirs": true}))
	if err != nil {
		t.Fatalf("preview failed: %v stderr=%q", err, result.Stderr.Text)
	}
	if len(api.operations) != 0 || !strings.Contains(result.Stdout.Text, "Unpacks data/keep.txt (3 bytes) into unpacked (created).") || !strings.Contains(result.Stdout.Text, "kept and skipped") {
		t.Fatalf("operations=%v stdout=%q", api.operations, result.Stdout.Text)
	}
}

func TestFilesExtractAppliesWithYes(t *testing.T) {
	api := &archiveAPI{}
	result, err := runMCPToolAgainst(t, "berth_files_extract", api.handler(t), archiveInput(map[string]any{"archive": "data/keep.txt", "destination": "data/logs", "overwrite": true, "yes": true}))
	if err != nil {
		t.Fatalf("extract failed: %v stderr=%q", err, result.Stderr.Text)
	}
	if len(api.operations) != 1 || api.operations[0]["command"] != "extract-archive" || fmt.Sprint(api.operations[0]["options"]) != "[--archive data/keep.txt --destination data/logs --overwrite]" || !strings.Contains(result.Stdout.Text, "are replaced") {
		t.Fatalf("operations=%v stdout=%q", api.operations, result.Stdout.Text)
	}
}

func TestFilesExtractRefusesBeforeStarting(t *testing.T) {
	for _, test := range []struct {
		name, message string
		input         map[string]any
	}{
		{"missing archive", "gone.zip does not exist", map[string]any{"archive": "gone.zip", "yes": true}},
		{"directory as archive", "data is a directory", map[string]any{"archive": "data", "yes": true}},
		{"missing destination", "set create-dirs", map[string]any{"archive": "data/keep.txt", "destination": "new", "yes": true}},
		{"file as destination", "docker-compose.yml is a file", map[string]any{"archive": "data/keep.txt", "destination": "docker-compose.yml", "yes": true}},
	} {
		t.Run(test.name, func(t *testing.T) {
			api := &archiveAPI{}
			result, err := runMCPToolAgainst(t, "berth_files_extract", api.handler(t), archiveInput(test.input))
			if err == nil || len(api.operations) != 0 || !strings.Contains(result.Stderr.Text, test.message) {
				t.Fatalf("err=%v operations=%v stderr=%q", err, api.operations, result.Stderr.Text)
			}
		})
	}
}
