package cmd

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

const (
	storedSecret    = `{"name":"db_password","updated_at":"2026-11-30T20:00:00Z","path":"/var/lib/berth/secrets/app/db_password"}`
	secretValue     = "never-printed-7Hq2"
	secretsListPath = "/api/v1/servers/1/stacks/app/secrets"
	composePath     = "/api/v1/servers/1/stacks/app/compose"
)

type secretsAPI struct {
	stored   bool
	service  string
	declared string
	writes   []string
	patches  []map[string]any
}

func (api *secretsAPI) handler(t *testing.T) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		switch {
		case r.Method == http.MethodGet && r.URL.Path == secretsListPath:
			secrets := ""
			if api.stored {
				secrets = storedSecret
			}
			jsonReply(w, `{"success":true,"data":{"secrets":[`+secrets+`]}}`)
		case r.Method == http.MethodGet && r.URL.Path == composePath:
			service := api.service
			if service == "" {
				service = `{"image":"postgres:17"}`
			}
			declared := api.declared
			if declared == "" {
				declared = "{}"
			}
			jsonReply(w, `{"success":true,"data":{"compose_file":"docker-compose.yml","services":{"db":`+service+`},"secrets":`+declared+`}}`)
		case r.Method == http.MethodPatch && r.URL.Path == composePath:
			var request map[string]any
			if err := json.Unmarshal(body, &request); err != nil {
				t.Errorf("patch body %s: %v", body, err)
			}
			if request["preview"] == false {
				api.patches = append(api.patches, request["changes"].(map[string]any))
			}
			jsonReply(w, `{"success":true,"data":{"success":true,"original_yaml":"a\n","modified_yaml":"b\n"}}`)
		case strings.HasPrefix(r.URL.Path, secretsListPath+"/"):
			api.writes = append(api.writes, r.Method+" "+strings.TrimPrefix(r.URL.Path, secretsListPath+"/")+" "+strings.TrimSpace(string(body)))
			w.WriteHeader(http.StatusNoContent)
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
			http.NotFound(w, r)
		}
	}
}

func secretsInput(extra map[string]any) map[string]any {
	input := map[string]any{"server-id": "1", "stack": "app"}
	for key, value := range extra {
		input[key] = value
	}
	return input
}

func TestSecretsSetPreviewsThenSendsTheValueWithoutPrintingIt(t *testing.T) {
	for _, stored := range []bool{false, true} {
		preview := &secretsAPI{stored: stored}
		result, err := runMCPToolAgainst(t, "berth_secrets_set", preview.handler(t), secretsInput(map[string]any{"name": "db_password", "value": secretValue}))
		want := "Creates secret db_password with the given value."
		if stored {
			want = "Replaces secret db_password, last written 2026-11-30T20:00:00Z, with the given value."
		}
		if err != nil || len(preview.writes) != 0 || !strings.Contains(result.Stdout.Text, want) {
			t.Fatalf("preview err=%v writes=%v stdout=%q", err, preview.writes, result.Stdout.Text)
		}

		applied := &secretsAPI{stored: stored}
		result, err = runMCPToolAgainst(t, "berth_secrets_set", applied.handler(t), secretsInput(map[string]any{"name": "db_password", "value": secretValue, "yes": true}))
		if err != nil || len(applied.writes) != 1 || applied.writes[0] != `PUT db_password {"value":"`+secretValue+`"}` {
			t.Fatalf("apply err=%v writes=%v stderr=%q", err, applied.writes, result.Stderr.Text)
		}
		if strings.Contains(result.Stdout.Text+result.Stderr.Text, secretValue) {
			t.Fatalf("the value was printed: %q %q", result.Stdout.Text, result.Stderr.Text)
		}
	}
}

func TestSecretsSetRefusesAnEmptyValue(t *testing.T) {
	api := &secretsAPI{}
	if _, err := runMCPToolAgainst(t, "berth_secrets_set", api.handler(t), secretsInput(map[string]any{"name": "db_password", "value": "", "yes": true})); err == nil || len(api.writes) != 0 {
		t.Fatalf("empty value accepted: err=%v writes=%v", err, api.writes)
	}
}

func TestSecretsGenerateSendsTheChosenSettings(t *testing.T) {
	for _, tc := range []struct {
		input map[string]any
		body  string
	}{
		{map[string]any{}, `{"digits":true,"exclude_ambiguous":false,"length":32,"lowercase":true,"symbols":false,"uppercase":true}`},
		{map[string]any{"length": 6, "lowercase": false, "uppercase": false, "exclude-ambiguous": true}, `{"digits":true,"exclude_ambiguous":true,"length":6,"lowercase":false,"symbols":false,"uppercase":false}`},
	} {
		api := &secretsAPI{}
		tc.input["name"], tc.input["yes"] = "pin", true
		result, err := runMCPToolAgainst(t, "berth_secrets_generate", api.handler(t), secretsInput(tc.input))
		if err != nil || len(api.writes) != 1 {
			t.Fatalf("err=%v writes=%v stderr=%q", err, api.writes, result.Stderr.Text)
		}
		var sent, want any
		_ = json.Unmarshal([]byte(strings.TrimPrefix(api.writes[0], "POST pin/generate ")), &sent)
		_ = json.Unmarshal([]byte(tc.body), &want)
		if !strings.HasPrefix(api.writes[0], "POST pin/generate ") || fmtJSON(sent) != fmtJSON(want) {
			t.Fatalf("sent %q, want body %s", api.writes[0], tc.body)
		}
	}
}

func fmtJSON(value any) string {
	encoded, _ := json.Marshal(value)
	return string(encoded)
}

func TestSecretsDeleteRefusesAMissingSecretAndDeletesAnExistingOne(t *testing.T) {
	missing := &secretsAPI{}
	if _, err := runMCPToolAgainst(t, "berth_secrets_delete", missing.handler(t), secretsInput(map[string]any{"name": "db_password", "yes": true})); err == nil || len(missing.writes) != 0 {
		t.Fatalf("missing secret: err=%v writes=%v", err, missing.writes)
	}
	existing := &secretsAPI{stored: true}
	result, err := runMCPToolAgainst(t, "berth_secrets_delete", existing.handler(t), secretsInput(map[string]any{"name": "db_password", "yes": true}))
	if err != nil || len(existing.writes) != 1 || existing.writes[0] != "DELETE db_password " {
		t.Fatalf("err=%v writes=%v stderr=%q", err, existing.writes, result.Stderr.Text)
	}
}

func TestSecretsUploadSendsTheApprovedFile(t *testing.T) {
	api := &secretsAPI{}
	server := httptest.NewServer(withServerVersion(api.handler(t)))
	t.Cleanup(server.Close)
	executor, tools := uploadTestExecutor(t, &uploadTestAPI{server: server}, "")
	local := localFile(t, t.TempDir(), "password.txt", []byte(secretValue))
	result, err, asked := approveUpload(t, executor, tools["berth_secrets_upload"], secretsInput(map[string]any{"local-path": local, "secret": "db_password"}), accepted, nil)
	if err != nil {
		t.Fatalf("upload failed: %v stderr=%q", err, result.Stderr.Text)
	}
	if !strings.Contains(asked, local) || !strings.Contains(asked, "as secret db_password") {
		t.Fatalf("approval did not describe the upload: %q", asked)
	}
	if len(api.writes) != 1 || api.writes[0] != `PUT db_password {"value":"`+secretValue+`"}` {
		t.Fatalf("writes %v", api.writes)
	}
	if strings.Contains(result.Stdout.Text+result.Stderr.Text, secretValue) {
		t.Fatalf("the value was printed: %q", result.Stdout.Text)
	}
}

func TestComposeAttachSecretDeclaresAndAttachesAStoredSecret(t *testing.T) {
	notStored := &secretsAPI{}
	if _, err := runMCPToolAgainst(t, "berth_compose_attach_secret", notStored.handler(t), secretsInput(map[string]any{"service": "db", "secret": "db_password", "yes": true})); err == nil || len(notStored.patches) != 0 {
		t.Fatalf("attached a secret that is not stored: err=%v patches=%v", err, notStored.patches)
	}

	api := &secretsAPI{stored: true, service: `{"image":"postgres:17","secrets":["other"]}`}
	result, err := runMCPToolAgainst(t, "berth_compose_attach_secret", api.handler(t), secretsInput(map[string]any{"service": "db", "secret": "db_password", "env": "POSTGRES_PASSWORD_FILE", "yes": true}))
	if err != nil || len(api.patches) != 1 {
		t.Fatalf("err=%v patches=%v stderr=%q", err, api.patches, result.Stderr.Text)
	}
	want := `{"secret_changes":{"db_password":{"file":"/var/lib/berth/secrets/app/db_password"}},"service_changes":{"db":{"environment":{"POSTGRES_PASSWORD_FILE":"/run/secrets/db_password"},"secrets":["other","db_password"]}}}`
	if got := fmtJSON(api.patches[0]); got != want {
		t.Fatalf("patch %s\nwant  %s", got, want)
	}
}

func TestComposeAttachSecretRefusesADifferentDeclarationAndLongSyntax(t *testing.T) {
	for name, api := range map[string]*secretsAPI{
		"different source": {stored: true, declared: `{"db_password":{"file":"./db_password.txt"}}`},
		"long syntax":      {stored: true, service: `{"image":"postgres:17","secrets":[{"source":"other","target":"x"}]}`},
	} {
		if _, err := runMCPToolAgainst(t, "berth_compose_attach_secret", api.handler(t), secretsInput(map[string]any{"service": "db", "secret": "db_password", "yes": true})); err == nil || len(api.patches) != 0 {
			t.Fatalf("%s: err=%v patches=%v", name, err, api.patches)
		}
	}
}

func TestComposeDetachSecretRemovesItAndCanEmptyTheList(t *testing.T) {
	api := &secretsAPI{service: `{"image":"postgres:17","secrets":["db_password"]}`}
	result, err := runMCPToolAgainst(t, "berth_compose_detach_secret", api.handler(t), secretsInput(map[string]any{"service": "db", "secret": "db_password", "env": "POSTGRES_PASSWORD_FILE", "yes": true}))
	if err != nil || len(api.patches) != 1 {
		t.Fatalf("err=%v patches=%v stderr=%q", err, api.patches, result.Stderr.Text)
	}
	want := `{"service_changes":{"db":{"environment":{"POSTGRES_PASSWORD_FILE":null},"secrets":[]}}}`
	if got := fmtJSON(api.patches[0]); got != want {
		t.Fatalf("patch %s\nwant  %s", got, want)
	}
	absent := &secretsAPI{}
	if _, err := runMCPToolAgainst(t, "berth_compose_detach_secret", absent.handler(t), secretsInput(map[string]any{"service": "db", "secret": "db_password", "yes": true})); err == nil || len(absent.patches) != 0 {
		t.Fatalf("detached a secret the service does not have: err=%v", err)
	}
}
