package cmd

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Tech-Arch1tect/berth-cli/pkg/config"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestMain(m *testing.M) {
	if os.Getenv("BERTH_MCP_TEST_CHILD") == "1" {
		if err := Execute(); err != nil {
			fmt.Fprintf(os.Stderr, "Error: %v\n", err)
			os.Exit(1)
		}
		os.Exit(0)
	}
	os.Exit(m.Run())
}

type uploadTestAPI struct {
	mu      sync.Mutex
	entries []map[string]any
	missing map[string]bool
	reads   int
	writes  []map[string]any
	uploads []uploadTestFile
	server  *httptest.Server
}

type uploadTestFile struct {
	path    string
	content []byte
}

func (api *uploadTestAPI) serve(t *testing.T) {
	t.Helper()
	api.server = httptest.NewServer(withServerVersion(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		api.mu.Lock()
		defer api.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		prefix := "/api/v1/servers/1/stacks/app/files"
		switch {
		case r.Method == http.MethodGet && r.URL.Path == prefix:
			if api.missing[r.URL.Query().Get("filePath")] {
				w.WriteHeader(http.StatusBadRequest)
				fmt.Fprint(w, `{"success":false,"data":{},"error":{"code":"bad_request","message":"agent rejected the file request: path not found"}}`)
				return
			}
			json.NewEncoder(w).Encode(map[string]any{"success": true, "data": map[string]any{"path": r.URL.Query().Get("filePath"), "entries": api.entries}})
		case r.Method == http.MethodGet && r.URL.Path == prefix+"/read":
			api.reads++
			fmt.Fprint(w, `{"success":true,"data":{"path":"x","content":"old","encoding":"utf-8","size":3}}`)
		case r.Method == http.MethodPost && r.URL.Path == prefix+"/write":
			var body map[string]any
			json.NewDecoder(r.Body).Decode(&body)
			api.writes = append(api.writes, body)
			fmt.Fprint(w, `{"success":true,"data":{"message":"written"}}`)
		case r.Method == http.MethodPost && r.URL.Path == prefix+"/upload":
			file, _, err := r.FormFile("file")
			if err != nil {
				http.Error(w, `{"success":false,"data":{},"error":{"code":"bad_request","message":"file is required"}}`, http.StatusBadRequest)
				return
			}
			content, _ := io.ReadAll(file)
			api.uploads = append(api.uploads, uploadTestFile{path: r.FormValue("filePath"), content: content})
			fmt.Fprint(w, `{"success":true,"data":{"message":"uploaded"}}`)
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL)
			http.Error(w, "unexpected", http.StatusNotFound)
		}
	})))
	t.Cleanup(api.server.Close)
}

func (api *uploadTestAPI) requests() int {
	api.mu.Lock()
	defer api.mu.Unlock()
	return api.reads + len(api.writes) + len(api.uploads)
}

func uploadTestExecutor(t *testing.T, api *uploadTestAPI, uploadDir string) (*mcpExecutor, map[string]mcpCommand) {
	t.Helper()
	t.Setenv("BERTH_MCP_TEST_CHILD", "1")
	executor, err := newMCPExecutor(&config.Config{Server: api.server.URL, APIKey: "upload-test-api-key"})
	if err != nil {
		t.Fatal(err)
	}
	executor.uploadDir = uploadDir
	commands, err := collectMCPCommands(rootCmd)
	if err != nil {
		t.Fatal(err)
	}
	byName := make(map[string]mcpCommand)
	for _, command := range commands {
		byName[command.tool.Name] = command
	}
	return executor, byName
}

func uploadTestInput(extra map[string]any) map[string]any {
	input := map[string]any{"server-id": "1", "stack": "app"}
	for key, value := range extra {
		input[key] = value
	}
	return input
}

func localFile(t *testing.T, dir, name string, content []byte) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, content, 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

type uploadAnswer struct {
	action string
	ticked bool
}

func approveUpload(t *testing.T, executor *mcpExecutor, command mcpCommand, input map[string]any, answer uploadAnswer, between func(*mcp.CallToolParamsRaw)) (mcpExecutionResult, error, string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	inputRequired, result, err := executor.upload(ctx, command, input, nil, true)
	if inputRequired == nil {
		return result, err, ""
	}
	request, _ := inputRequired.InputRequests[mcpUploadInputKey].(*mcp.ElicitParams)
	if request == nil || inputRequired.RequestState == "" || len(inputRequired.Content) != 0 {
		t.Fatalf("upload did not ask for approval: %+v", inputRequired)
	}
	params := &mcp.CallToolParamsRaw{
		InputResponses: mcp.InputResponseMap{mcpUploadInputKey: &mcp.ElicitResult{Action: answer.action, Content: map[string]any{mcpUploadInputKey: answer.ticked}}},
		RequestState:   inputRequired.RequestState,
	}
	if between != nil {
		between(params)
	}
	again, result, err := executor.upload(ctx, command, input, params, true)
	if again != nil {
		t.Fatalf("approved upload asked again: %+v", again)
	}
	return result, err, request.Message
}

var accepted = uploadAnswer{action: "accept", ticked: true}

func TestFilesWriteSendsContentLargerThanAnArgument(t *testing.T) {
	api := &uploadTestAPI{}
	api.serve(t)
	executor, tools := uploadTestExecutor(t, api, "")
	content := strings.Repeat("x", 300<<10)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	result, err := executor.execute(ctx, tools["berth_files_write"], uploadTestInput(map[string]any{"path": "big.txt", "content": content, "yes": true}))
	if err != nil {
		t.Fatalf("write failed: %v stderr=%q", err, result.Stderr.Text)
	}
	if len(api.writes) != 1 || api.writes[0]["content"] != content {
		t.Fatalf("content did not arrive intact: writes=%d", len(api.writes))
	}
}

func TestFilesWritePreviewsLargeFilesBySize(t *testing.T) {
	api := &uploadTestAPI{entries: []map[string]any{{"name": "dump.sql", "path": "dump.sql", "is_directory": false, "size": 20 << 20, "mode": "-rw-r--r--", "mod_time": "2026-11-01T10:00:00Z"}}}
	api.serve(t)
	executor, tools := uploadTestExecutor(t, api, "")
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	result, err := executor.execute(ctx, tools["berth_files_write"], uploadTestInput(map[string]any{"path": "dump.sql", "content": "new"}))
	if err != nil {
		t.Fatalf("preview failed: %v stderr=%q", err, result.Stderr.Text)
	}
	if !strings.Contains(result.Stdout.Text, "Replaces dump.sql (20971520 bytes) with 3 bytes.") || api.reads != 0 || len(api.writes) != 0 {
		t.Fatalf("large file preview read or wrote: stdout=%q reads=%d writes=%d", result.Stdout.Text, api.reads, len(api.writes))
	}
}

func TestMCPUploadSendsApprovedFile(t *testing.T) {
	for _, existing := range []bool{false, true} {
		t.Run(fmt.Sprint(existing), func(t *testing.T) {
			api := &uploadTestAPI{}
			if existing {
				api.entries = []map[string]any{{"name": "site.tar.gz", "path": "data/site.tar.gz", "is_directory": false, "size": 7, "mode": "-rw-r--r--", "mod_time": "2026-11-01T10:00:00Z"}}
			}
			api.serve(t)
			executor, tools := uploadTestExecutor(t, api, "")
			content := []byte(strings.Repeat("\x00\xffbinary", 40000))
			local := localFile(t, t.TempDir(), "site.tar.gz", content)
			result, err, asked := approveUpload(t, executor, tools["berth_files_upload"], uploadTestInput(map[string]any{"local-path": local, "path": "data/site.tar.gz"}), accepted, nil)
			if err != nil {
				t.Fatalf("upload failed: %v stderr=%q", err, result.Stderr.Text)
			}
			if !strings.Contains(asked, local) || !strings.Contains(asked, fmt.Sprintf("%d bytes", len(content))) || !strings.Contains(asked, "data/site.tar.gz") || !strings.Contains(asked, "stack app") {
				t.Fatalf("approval did not describe the upload: %q", asked)
			}
			if len(api.uploads) != 1 || api.uploads[0].path != "data/site.tar.gz" || string(api.uploads[0].content) != string(content) {
				t.Fatalf("file did not arrive intact: %d uploads", len(api.uploads))
			}
			want := fmt.Sprintf("Creates data/site.tar.gz (%d bytes).", len(content))
			if existing {
				want = fmt.Sprintf("Replaces data/site.tar.gz (7 bytes) with %d bytes.", len(content))
			}
			if !strings.Contains(result.Stdout.Text, want) {
				t.Fatalf("upload summary missing %q: %q", want, result.Stdout.Text)
			}
		})
	}
}

func TestMCPUploadWritesEmptyFiles(t *testing.T) {
	api := &uploadTestAPI{}
	api.serve(t)
	executor, tools := uploadTestExecutor(t, api, "")
	local := localFile(t, t.TempDir(), "empty", nil)
	if result, err, _ := approveUpload(t, executor, tools["berth_files_upload"], uploadTestInput(map[string]any{"local-path": local, "path": "empty"}), accepted, nil); err != nil {
		t.Fatalf("empty upload failed: %v stderr=%q", err, result.Stderr.Text)
	}
	if len(api.uploads) != 0 || len(api.writes) != 1 || api.writes[0]["content"] != "" || api.writes[0]["path"] != "empty" {
		t.Fatalf("empty file not written: uploads=%d writes=%v", len(api.uploads), api.writes)
	}
}

func TestMCPUploadIntoMissingDirectories(t *testing.T) {
	api := &uploadTestAPI{missing: map[string]bool{"new": true, "new/deeper": true}}
	api.serve(t)
	executor, tools := uploadTestExecutor(t, api, "")
	local := localFile(t, t.TempDir(), "f", []byte("payload"))
	result, err, _ := approveUpload(t, executor, tools["berth_files_upload"], uploadTestInput(map[string]any{"local-path": local, "path": "new/deeper/f"}), accepted, nil)
	if err != nil || !strings.Contains(result.Stdout.Text, "Creates the directory new/deeper.\nCreates new/deeper/f (7 bytes).") || len(api.uploads) != 1 {
		t.Fatalf("upload into a new directory failed: err=%v stdout=%q stderr=%q", err, result.Stdout.Text, result.Stderr.Text)
	}
}

func TestMCPUploadRefusesAFileWhereADirectoryIsNeeded(t *testing.T) {
	api := &uploadTestAPI{
		missing: map[string]bool{"conf": true},
		entries: []map[string]any{{"name": "conf", "path": "conf", "is_directory": false, "size": 1, "mode": "-rw-r--r--", "mod_time": "2026-11-01T10:00:00Z"}},
	}
	api.serve(t)
	executor, tools := uploadTestExecutor(t, api, "")
	local := localFile(t, t.TempDir(), "f", []byte("payload"))
	result, err, _ := approveUpload(t, executor, tools["berth_files_upload"], uploadTestInput(map[string]any{"local-path": local, "path": "conf/f"}), accepted, nil)
	if err == nil || !strings.Contains(result.Stderr.Text, "conf is a file, not a directory") || api.requests() != 0 {
		t.Fatalf("file in the way not refused: err=%v stderr=%q", err, result.Stderr.Text)
	}
}

func TestMCPUploadRefusesADirectoryTarget(t *testing.T) {
	api := &uploadTestAPI{entries: []map[string]any{{"name": "data", "path": "data", "is_directory": true, "size": 4096, "mode": "drwxr-xr-x", "mod_time": "2026-11-01T10:00:00Z"}}}
	api.serve(t)
	executor, tools := uploadTestExecutor(t, api, "")
	local := localFile(t, t.TempDir(), "f", []byte("x"))
	result, err, _ := approveUpload(t, executor, tools["berth_files_upload"], uploadTestInput(map[string]any{"local-path": local, "path": "data"}), accepted, nil)
	if err == nil || !strings.Contains(result.Stderr.Text, "data is a directory") || api.requests() != 0 {
		t.Fatalf("directory target not refused: stderr=%q err=%v", result.Stderr.Text, err)
	}
}

func TestMCPUploadRefusesUnapprovedOrChangedUploads(t *testing.T) {
	directory := t.TempDir()
	local := localFile(t, directory, "notes.txt", []byte("notes"))
	other := localFile(t, directory, "other.txt", []byte("other"))
	tests := []struct {
		name    string
		answer  uploadAnswer
		between func(*mcp.CallToolParamsRaw)
		message string
	}{
		{"declined", uploadAnswer{action: "decline"}, nil, "declined"},
		{"accepted but unticked", uploadAnswer{action: "accept"}, nil, "declined"},
		{"forged state", accepted, func(params *mcp.CallToolParamsRaw) {
			payload, signature, _ := strings.Cut(params.RequestState, ".")
			params.RequestState = payload + "." + strings.Repeat("A", len(signature))
		}, "could not be verified"},
		{"missing state", accepted, func(params *mcp.CallToolParamsRaw) { params.RequestState = "" }, "could not be verified"},
		{"file changed after approval", accepted, func(*mcp.CallToolParamsRaw) {
			os.WriteFile(local, []byte("notes and more"), 0o600)
		}, "changed after it was approved"},
		{"file swapped after approval", accepted, func(*mcp.CallToolParamsRaw) {
			os.Rename(other, local)
		}, "changed after it was approved"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			os.WriteFile(local, []byte("notes"), 0o600)
			os.WriteFile(other, []byte("other"), 0o600)
			api := &uploadTestAPI{}
			api.serve(t)
			executor, tools := uploadTestExecutor(t, api, directory)
			_, err, _ := approveUpload(t, executor, tools["berth_files_upload"], uploadTestInput(map[string]any{"local-path": local, "path": "notes.txt"}), test.answer, test.between)
			if err == nil || !strings.Contains(err.Error(), test.message) || api.requests() != 0 {
				t.Fatalf("upload not refused: err=%v requests=%d", err, api.requests())
			}
		})
	}
}

func TestMCPUploadRefusesChangedArgumentsAfterApproval(t *testing.T) {
	api := &uploadTestAPI{}
	api.serve(t)
	executor, tools := uploadTestExecutor(t, api, "")
	local := localFile(t, t.TempDir(), "notes.txt", []byte("notes"))
	ctx := context.Background()
	inputRequired, _, _ := executor.upload(ctx, tools["berth_files_upload"], uploadTestInput(map[string]any{"local-path": local, "path": "notes.txt"}), nil, true)
	params := &mcp.CallToolParamsRaw{
		InputResponses: mcp.InputResponseMap{mcpUploadInputKey: &mcp.ElicitResult{Action: "accept", Content: map[string]any{mcpUploadInputKey: true}}},
		RequestState:   inputRequired.RequestState,
	}
	_, _, err := executor.upload(ctx, tools["berth_files_upload"], uploadTestInput(map[string]any{"local-path": local, "path": "elsewhere.txt"}), params, true)
	if err == nil || !strings.Contains(err.Error(), "changed after it was approved") || api.requests() != 0 {
		t.Fatalf("changed target accepted: err=%v requests=%d", err, api.requests())
	}
}

func TestMCPUploadWithoutElicitationNeedsTheUploadDirectory(t *testing.T) {
	allowed := t.TempDir()
	outside := t.TempDir()
	inside := localFile(t, allowed, "inside.txt", []byte("inside"))
	secret := localFile(t, outside, "secret.txt", []byte("secret"))
	escape := filepath.Join(allowed, "escape.txt")
	if err := os.Symlink(secret, escape); err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name     string
		dir      string
		local    string
		uploaded bool
		message  string
	}{
		{"no directory configured", "", inside, false, "BERTH_MCP_UPLOAD_DIR"},
		{"inside the directory", allowed, inside, true, ""},
		{"outside the directory", allowed, secret, false, "BERTH_MCP_UPLOAD_DIR"},
		{"symlink out of the directory", allowed, escape, false, "BERTH_MCP_UPLOAD_DIR"},
		{"not a regular file", allowed, allowed, false, "regular file"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			api := &uploadTestAPI{}
			api.serve(t)
			executor, tools := uploadTestExecutor(t, api, test.dir)
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			inputRequired, _, err := executor.upload(ctx, tools["berth_files_upload"], uploadTestInput(map[string]any{"local-path": test.local, "path": "out.txt"}), nil, false)
			if inputRequired != nil {
				t.Fatal("asked for approval from a client that cannot answer")
			}
			if test.uploaded {
				if err != nil || len(api.uploads) != 1 || string(api.uploads[0].content) != "inside" {
					t.Fatalf("upload inside the directory failed: err=%v uploads=%d", err, len(api.uploads))
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), test.message) || api.requests() != 0 {
				t.Fatalf("upload not refused: err=%v requests=%d", err, api.requests())
			}
		})
	}
}

func TestMCPUploadIsNeverRunWithoutApproval(t *testing.T) {
	api := &uploadTestAPI{}
	api.serve(t)
	executor, tools := uploadTestExecutor(t, api, "")
	local := localFile(t, t.TempDir(), "f", []byte("x"))
	_, err := executor.execute(context.Background(), tools["berth_files_upload"], uploadTestInput(map[string]any{"local-path": local, "path": "f"}))
	if err == nil || api.requests() != 0 {
		t.Fatalf("upload ran through the generic path: err=%v", err)
	}
	if _, exists := tools["berth_files_upload"].tool.InputSchema.(map[string]any)["properties"].(map[string]any)["yes"]; exists {
		t.Fatal("upload exposes a yes flag that would skip approval")
	}
}

func TestMCPUploadDirMustBeADirectory(t *testing.T) {
	t.Setenv("BERTH_MCP_UPLOAD_DIR", "")
	if dir, err := mcpLocalDir("BERTH_MCP_UPLOAD_DIR"); dir != "" || err != nil {
		t.Fatalf("unset directory: %q %v", dir, err)
	}
	t.Setenv("BERTH_MCP_UPLOAD_DIR", filepath.Join(t.TempDir(), "missing"))
	if _, err := mcpLocalDir("BERTH_MCP_UPLOAD_DIR"); err == nil {
		t.Fatal("missing directory accepted")
	}
	t.Setenv("BERTH_MCP_UPLOAD_DIR", localFile(t, t.TempDir(), "file", nil))
	if _, err := mcpLocalDir("BERTH_MCP_UPLOAD_DIR"); err == nil {
		t.Fatal("file accepted as upload directory")
	}
}

func TestMCPUploadAsksTheUserThroughElicitation(t *testing.T) {
	for _, test := range []struct {
		name     string
		handler  func(context.Context, *mcp.ElicitRequest) (*mcp.ElicitResult, error)
		uploaded bool
	}{
		{"accepted and ticked", func(context.Context, *mcp.ElicitRequest) (*mcp.ElicitResult, error) {
			return &mcp.ElicitResult{Action: "accept", Content: map[string]any{"upload": true}}, nil
		}, true},
		{"accepted but unticked", func(context.Context, *mcp.ElicitRequest) (*mcp.ElicitResult, error) {
			return &mcp.ElicitResult{Action: "accept", Content: map[string]any{"upload": false}}, nil
		}, false},
		{"declined", func(context.Context, *mcp.ElicitRequest) (*mcp.ElicitResult, error) {
			return &mcp.ElicitResult{Action: "decline"}, nil
		}, false},
		{"client without elicitation", nil, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			api := &uploadTestAPI{}
			api.serve(t)
			executor, _ := uploadTestExecutor(t, api, "")
			commands, err := collectMCPCommands(rootCmd)
			if err != nil {
				t.Fatal(err)
			}
			server := mcp.NewServer(&mcp.Implementation{Name: "berth-cli", Version: "test"}, nil)
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			if err := registerMCPTools(server, commands, executor, ctx); err != nil {
				t.Fatal(err)
			}
			serverTransport, clientTransport := mcp.NewInMemoryTransports()
			if _, err := server.Connect(ctx, serverTransport, nil); err != nil {
				t.Fatal(err)
			}
			client := mcp.NewClient(&mcp.Implementation{Name: "test-client", Version: "test"}, &mcp.ClientOptions{ElicitationHandler: test.handler})
			session, err := client.Connect(ctx, clientTransport, nil)
			if err != nil {
				t.Fatal(err)
			}
			defer session.Close()
			local := localFile(t, t.TempDir(), "notes.txt", []byte("notes"))
			result, err := session.CallTool(ctx, &mcp.CallToolParams{Name: "berth_files_upload", Arguments: uploadTestInput(map[string]any{"local-path": local, "path": "notes.txt"})})
			if err != nil {
				t.Fatal(err)
			}
			if test.uploaded != !result.IsError || test.uploaded != (len(api.uploads) == 1) {
				t.Fatalf("uploaded=%d isError=%v content=%+v", len(api.uploads), result.IsError, result.Content[0])
			}
		})
	}
}
