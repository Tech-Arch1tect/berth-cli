package cmd

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
)

const registryFixture = `{"id":4,"created_at":"2026-11-28T09:00:00Z","updated_at":"2026-11-29T09:00:00Z","server_id":1,"stack_pattern":"web-*","registry_url":"ghcr.io","image_pattern":"ghcr.io/acme/*","username":"deploy"}`

type registryAPI struct {
	leak    bool
	deletes []string
}

func (api *registryAPI) handler(t *testing.T) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		credential := registryFixture
		if api.leak {
			credential = strings.TrimSuffix(credential, "}") + `,"password":"hunter2-secret"}`
		}
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/servers/1/registries":
			jsonReply(w, `{"success":true,"data":{"credentials":[`+credential+`]}}`)
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/servers/1/registries/4":
			jsonReply(w, `{"success":true,"data":{"credential":`+credential+`}}`)
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/servers/1/registries/9":
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusNotFound)
			fmt.Fprint(w, `{"success":false,"data":{},"error":{"code":"not_found","message":"Registry credential not found"}}`)
		case r.Method == http.MethodDelete && strings.HasPrefix(r.URL.Path, "/api/v1/servers/1/registries/"):
			api.deletes = append(api.deletes, strings.TrimPrefix(r.URL.Path, "/api/v1/servers/1/registries/"))
			jsonReply(w, `{"success":true,"data":{"message":"Credential deleted successfully"}}`)
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
			http.NotFound(w, r)
		}
	}
}

func TestRegistriesListAndShowReturnTheCredentialFields(t *testing.T) {
	want := "map[created_at:2026-11-28T09:00:00Z id:4 image_pattern:ghcr.io/acme/* registry_url:ghcr.io stack_pattern:web-* updated_at:2026-11-29T09:00:00Z username:deploy]"
	result, err := runMCPToolAgainst(t, "berth_registries_list", (&registryAPI{}).handler(t), map[string]any{"server-id": "1"})
	rows, _ := result.Data.([]any)
	if err != nil || len(rows) != 1 || fmt.Sprint(rows[0]) != want {
		t.Fatalf("list err=%v data=%v stderr=%q", err, result.Data, result.Stderr.Text)
	}
	result, err = runMCPToolAgainst(t, "berth_registries_show", (&registryAPI{}).handler(t), map[string]any{"server-id": "1", "id": "4"})
	if err != nil || fmt.Sprint(result.Data) != want {
		t.Fatalf("show err=%v data=%v stderr=%q", err, result.Data, result.Stderr.Text)
	}
}

func TestRegistriesNeverPrintAPassword(t *testing.T) {
	for tool, input := range map[string]map[string]any{
		"berth_registries_list": {"server-id": "1"},
		"berth_registries_show": {"server-id": "1", "id": "4"},
	} {
		api := &registryAPI{leak: true}
		result, _ := runMCPToolAgainst(t, tool, api.handler(t), input)
		if !strings.Contains(result.Stderr.Text, "failed to") || strings.Contains(fmt.Sprint(result.Data)+result.Stdout.Text+result.Stderr.Text, "hunter2-secret") {
			t.Fatalf("%s: data=%v stdout=%q stderr=%q", tool, result.Data, result.Stdout.Text, result.Stderr.Text)
		}
	}
}

func TestRegistriesDeletePreviewsThenDeletes(t *testing.T) {
	api := &registryAPI{}
	result, err := runMCPToolAgainst(t, "berth_registries_delete", api.handler(t), map[string]any{"server-id": "1", "id": "4"})
	if err != nil || len(api.deletes) != 0 || !strings.Contains(result.Stdout.Text, "Deletes registry credential 4 of server 1: ghcr.io as deploy, for stacks web-* and ghcr.io/acme/*.") {
		t.Fatalf("preview err=%v deletes=%v stdout=%q", err, api.deletes, result.Stdout.Text)
	}
	result, err = runMCPToolAgainst(t, "berth_registries_delete", api.handler(t), map[string]any{"server-id": "1", "id": "4", "yes": true})
	if err != nil || fmt.Sprint(api.deletes) != "[4]" || !strings.Contains(result.Stdout.Text, "Deleted registry credential 4.") {
		t.Fatalf("delete err=%v deletes=%v stdout=%q", err, api.deletes, result.Stdout.Text)
	}
}

func TestRegistriesDeleteRefusesAnUnknownCredentialFirst(t *testing.T) {
	for _, id := range []string{"9", "abc", "0"} {
		api := &registryAPI{}
		result, err := runMCPToolAgainst(t, "berth_registries_delete", api.handler(t), map[string]any{"server-id": "1", "id": id, "yes": true})
		if err == nil || len(api.deletes) != 0 {
			t.Fatalf("id %s: err=%v deletes=%v stderr=%q", id, err, api.deletes, result.Stderr.Text)
		}
	}
}
