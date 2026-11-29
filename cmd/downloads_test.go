package cmd

import (
	"context"
	"errors"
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

type downloadTestAPI struct {
	mu       sync.Mutex
	requests []string
}

func (api *downloadTestAPI) handler(t *testing.T) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		api.mu.Lock()
		api.requests = append(api.requests, r.URL.Path+"?"+r.URL.RawQuery)
		api.mu.Unlock()
		switch r.URL.Path {
		case "/api/v1/servers/1/stacks/app/files/download":
			w.Header().Set("Content-Type", "application/octet-stream")
			w.Write([]byte("remote content"))
		case "/api/v1/servers/1/stacks/app/backups/b-1/download":
			w.Header().Set("Content-Type", "application/octet-stream")
			w.Write([]byte("backup content"))
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL)
			http.NotFound(w, r)
		}
	}
}

func downloadTestExecutor(t *testing.T, api *downloadTestAPI, downloadDir string) (*mcpExecutor, map[string]mcpCommand) {
	t.Helper()
	server := httptest.NewServer(withServerVersion(api.handler(t)))
	t.Cleanup(server.Close)
	t.Setenv("BERTH_MCP_TEST_CHILD", "1")
	executor, err := newMCPExecutor(&config.Config{Server: server.URL, APIKey: "download-test-api-key"})
	if err != nil {
		t.Fatal(err)
	}
	executor.downloadDir = downloadDir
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

func fileDownloadInput(local string, extra map[string]any) map[string]any {
	input := map[string]any{"server-id": "1", "stack": "app", "path": "config/app.env", "local-path": local}
	for key, value := range extra {
		input[key] = value
	}
	return input
}

func approveDownload(t *testing.T, executor *mcpExecutor, command mcpCommand, input map[string]any, answer uploadAnswer, change func(map[string]any)) (mcpExecutionResult, error, string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	inputRequired, result, err := executor.download(ctx, command, input, nil, true)
	if inputRequired == nil {
		return result, err, ""
	}
	request, _ := inputRequired.InputRequests[mcpDownloadInputKey].(*mcp.ElicitParams)
	if request == nil || inputRequired.RequestState == "" {
		t.Fatalf("download did not ask for approval: %+v", inputRequired)
	}
	params := &mcp.CallToolParamsRaw{
		InputResponses: mcp.InputResponseMap{mcpDownloadInputKey: &mcp.ElicitResult{Action: answer.action, Content: map[string]any{mcpDownloadInputKey: answer.ticked}}},
		RequestState:   inputRequired.RequestState,
	}
	if change != nil {
		change(input)
	}
	again, result, err := executor.download(ctx, command, input, params, true)
	if again != nil {
		t.Fatalf("approved download asked again: %+v", again)
	}
	return result, err, request.Message
}

func TestSaveDownloadNeverReplacesWithoutOverwrite(t *testing.T) {
	dir := t.TempDir()
	existing := localFile(t, dir, "existing", []byte("keep"))
	if _, err := saveDownload(existing, false, strings.NewReader("new")); err == nil {
		t.Fatal("existing file replaced without overwrite")
	}
	if content, _ := os.ReadFile(existing); string(content) != "keep" {
		t.Fatalf("existing file changed to %q", content)
	}
	written, err := saveDownload(filepath.Join(dir, "fresh"), false, strings.NewReader("new"))
	if content, _ := os.ReadFile(filepath.Join(dir, "fresh")); err != nil || written != 3 || string(content) != "new" {
		t.Fatalf("fresh download written=%d err=%v content=%q", written, err, content)
	}
}

func TestSaveDownloadOverwriteReplacesASymlinkInsteadOfFollowingIt(t *testing.T) {
	dir := t.TempDir()
	outside := localFile(t, t.TempDir(), "outside", []byte("untouched"))
	link := filepath.Join(dir, "link")
	if err := os.Symlink(outside, link); err != nil {
		t.Fatal(err)
	}
	if _, err := saveDownload(link, false, strings.NewReader("new")); err == nil {
		t.Fatal("symlink followed without overwrite")
	}
	if _, err := saveDownload(link, true, strings.NewReader("new")); err != nil {
		t.Fatal(err)
	}
	info, _ := os.Lstat(link)
	content, _ := os.ReadFile(link)
	untouched, _ := os.ReadFile(outside)
	if info.Mode()&os.ModeSymlink != 0 || string(content) != "new" || string(untouched) != "untouched" {
		t.Fatalf("mode=%v content=%q outside=%q", info.Mode(), content, untouched)
	}
}

type failingReader struct{}

func (failingReader) Read([]byte) (int, error) { return 0, errors.New("connection reset") }

func TestSaveDownloadRemovesAPartialFile(t *testing.T) {
	dir := t.TempDir()
	existing := localFile(t, dir, "existing", []byte("keep"))
	if _, err := saveDownload(filepath.Join(dir, "fresh"), false, failingReader{}); err == nil {
		t.Fatal("failed download reported success")
	}
	if _, err := saveDownload(existing, true, failingReader{}); err == nil {
		t.Fatal("failed overwrite reported success")
	}
	entries, _ := os.ReadDir(dir)
	content, _ := os.ReadFile(existing)
	if len(entries) != 1 || string(content) != "keep" {
		t.Fatalf("entries=%v existing=%q", entries, content)
	}
}

func TestMCPDownloadAsksTheUserForTheExactPath(t *testing.T) {
	for _, test := range []struct {
		name    string
		answer  uploadAnswer
		change  func(map[string]any)
		written bool
		message string
	}{
		{"accepted", accepted, nil, true, ""},
		{"declined", uploadAnswer{action: "decline"}, nil, false, "declined"},
		{"accepted but unticked", uploadAnswer{action: "accept"}, nil, false, "declined"},
		{"path changed after approval", accepted, func(input map[string]any) { input["path"] = "secrets.env" }, false, "changed after it was approved"},
	} {
		t.Run(test.name, func(t *testing.T) {
			api := &downloadTestAPI{}
			executor, tools := downloadTestExecutor(t, api, "")
			local := filepath.Join(t.TempDir(), "app.env")
			result, err, message := approveDownload(t, executor, tools["berth_files_download"], fileDownloadInput(local, nil), test.answer, test.change)
			if !strings.Contains(message, local) || strings.Contains(message, "replaced") {
				t.Fatalf("approval message %q", message)
			}
			content, readErr := os.ReadFile(local)
			if test.written {
				if err != nil || string(content) != "remote content" || !strings.Contains(result.Stdout.Text, "Saved config/app.env to "+local+" (14 bytes).") {
					t.Fatalf("err=%v content=%q stdout=%q stderr=%q", err, content, result.Stdout.Text, result.Stderr.Text)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), test.message) || readErr == nil || len(api.requests) != 0 {
				t.Fatalf("err=%v readErr=%v requests=%v", err, readErr, api.requests)
			}
		})
	}
}

func TestMCPDownloadNamesTheFileItReplaces(t *testing.T) {
	api := &downloadTestAPI{}
	executor, tools := downloadTestExecutor(t, api, "")
	local := localFile(t, t.TempDir(), "app.env", []byte("old"))
	ctx := context.Background()
	if _, _, err := executor.download(ctx, tools["berth_files_download"], fileDownloadInput(local, nil), nil, true); err == nil || !strings.Contains(err.Error(), "already exists") {
		t.Fatalf("existing file without overwrite: %v", err)
	}
	result, err, message := approveDownload(t, executor, tools["berth_files_download"], fileDownloadInput(local, map[string]any{"overwrite": true}), accepted, nil)
	content, _ := os.ReadFile(local)
	if err != nil || !strings.Contains(message, "The file already there is replaced.") || string(content) != "remote content" {
		t.Fatalf("err=%v message=%q content=%q stderr=%q", err, message, content, result.Stderr.Text)
	}
}

func TestMCPDownloadWithoutElicitationStaysInsideTheDownloadDir(t *testing.T) {
	downloads := t.TempDir()
	outside := t.TempDir()
	escape := filepath.Join(downloads, "escape")
	if err := os.Symlink(outside, escape); err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		name, dir, local string
		extra            map[string]any
		saved            string
	}{
		{"inside", downloads, filepath.Join(downloads, "app.env"), nil, filepath.Join(downloads, "app.env")},
		{"inside replacing", downloads, localFile(t, downloads, "old.env", []byte("old")), map[string]any{"overwrite": true}, filepath.Join(downloads, "old.env")},
		{"outside", downloads, filepath.Join(outside, "app.env"), nil, ""},
		{"through a symlinked directory", downloads, filepath.Join(escape, "app.env"), nil, ""},
		{"no download directory", "", filepath.Join(downloads, "other.env"), nil, ""},
	} {
		t.Run(test.name, func(t *testing.T) {
			api := &downloadTestAPI{}
			executor, tools := downloadTestExecutor(t, api, test.dir)
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			inputRequired, result, err := executor.download(ctx, tools["berth_files_download"], fileDownloadInput(test.local, test.extra), nil, false)
			if inputRequired != nil {
				t.Fatal("asked for approval without elicitation support")
			}
			if test.saved != "" {
				if content, _ := os.ReadFile(test.saved); err != nil || string(content) != "remote content" {
					t.Fatalf("err=%v content=%q stderr=%q", err, content, result.Stderr.Text)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), "BERTH_MCP_DOWNLOAD_DIR") || len(api.requests) != 0 {
				t.Fatalf("err=%v requests=%v", err, api.requests)
			}
			if _, statErr := os.Stat(filepath.Join(outside, "app.env")); statErr == nil {
				t.Fatal("download written outside the download directory")
			}
		})
	}
}

func TestMCPDownloadToolsNeverRunWithoutApproval(t *testing.T) {
	api := &downloadTestAPI{}
	local := filepath.Join(t.TempDir(), "backup.tar.gz")
	result, err := runMCPToolAgainst(t, "berth_backups_download", api.handler(t), map[string]any{"server-id": "1", "stack": "app", "backup-id": "b-1", "component": "stack-directory", "path": "/", "local-path": local})
	if err == nil || len(api.requests) != 0 || !strings.Contains(err.Error()+result.Stderr.Text, "BERTH_MCP_DOWNLOAD_DIR") {
		t.Fatalf("err=%v requests=%v stderr=%q", err, api.requests, result.Stderr.Text)
	}
	executor, tools := downloadTestExecutor(t, api, "")
	if _, err := executor.execute(context.Background(), tools["berth_backups_download"], map[string]any{"server-id": "1", "stack": "app", "backup-id": "b-1", "component": "stack-directory", "path": "/", "local-path": local}); err == nil || len(api.requests) != 0 {
		t.Fatal("download ran through the generic execution path")
	}
}

func TestMCPDownloadRefusesAFileThatAppearedAfterApproval(t *testing.T) {
	api := &downloadTestAPI{}
	executor, tools := downloadTestExecutor(t, api, "")
	local := filepath.Join(t.TempDir(), "app.env")
	_, err, message := approveDownload(t, executor, tools["berth_files_download"], fileDownloadInput(local, map[string]any{"overwrite": true}), accepted, func(map[string]any) {
		localFile(t, filepath.Dir(local), "app.env", []byte("appeared"))
	})
	content, _ := os.ReadFile(local)
	if strings.Contains(message, "replaced") || err == nil || !strings.Contains(err.Error(), "changed after it was approved") || string(content) != "appeared" || len(api.requests) != 0 {
		t.Fatalf("message=%q err=%v content=%q requests=%v", message, err, content, api.requests)
	}
}

func TestMCPBackupDownloadSendsComponentAndPath(t *testing.T) {
	api := &downloadTestAPI{}
	downloads := t.TempDir()
	executor, tools := downloadTestExecutor(t, api, downloads)
	local := filepath.Join(downloads, "data.tar.gz")
	_, result, err := executor.download(context.Background(), tools["berth_backups_download"], map[string]any{"server-id": "1", "stack": "app", "backup-id": "b-1", "component": "volume-app_data", "path": "/var/lib", "local-path": local}, nil, false)
	content, _ := os.ReadFile(local)
	if err != nil || string(content) != "backup content" || len(api.requests) != 1 || api.requests[0] != "/api/v1/servers/1/stacks/app/backups/b-1/download?component=volume-app_data&path=%2Fvar%2Flib" {
		t.Fatalf("err=%v content=%q requests=%v stderr=%q", err, content, api.requests, result.Stderr.Text)
	}
}
