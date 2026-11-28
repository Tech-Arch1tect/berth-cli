package cmd

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
)

type stackCreateAPI struct {
	canCreate bool
	exists    bool
	posted    []string
}

func (api *stackCreateAPI) handler(t *testing.T) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/servers/2/stacks/can-create":
			jsonReply(w, fmt.Sprintf(`{"success":true,"data":{"canCreate":%t}}`, api.canCreate))
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/servers/2/stacks/shop":
			if !api.exists {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusNotFound)
				fmt.Fprint(w, `{"success":false,"data":{},"error":{"code":"not_found","message":"Not Found"}}`)
				return
			}
			jsonReply(w, `{"success":true,"data":{"name":"shop","path":"/stacks/shop","compose_file":"docker-compose.yml","server_id":2,"server_name":"edge","services":[]}}`)
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/servers/2/stacks":
			body, _ := io.ReadAll(r.Body)
			var request struct {
				Name string `json:"name"`
			}
			if err := json.Unmarshal(body, &request); err != nil {
				t.Errorf("create body %q: %v", body, err)
			}
			api.posted = append(api.posted, request.Name)
			jsonReply(w, `{"success":true,"data":{"message":"created","stack":{"name":"shop","path":"/stacks/shop","compose_file":"docker-compose.yml","server_id":2,"server_name":"edge","is_healthy":false,"total_containers":0,"running_containers":0}}}`)
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
			http.NotFound(w, r)
		}
	}
}

func TestStackCreatePreviewsWithoutCreating(t *testing.T) {
	api := &stackCreateAPI{canCreate: true}
	result, err := runMCPToolAgainst(t, "berth_stack_create", api.handler(t), map[string]any{"server-id": "2", "name": "shop"})
	if err != nil {
		t.Fatalf("preview failed: %v stderr=%q", err, result.Stderr.Text)
	}
	if len(api.posted) != 0 || !strings.Contains(result.Stdout.Text, "Creates stack shop on server 2") || !strings.Contains(result.Stdout.Text, "Cancelled.") {
		t.Fatalf("posted=%v stdout=%q", api.posted, result.Stdout.Text)
	}
}

func TestStackCreateAppliesWithYes(t *testing.T) {
	api := &stackCreateAPI{canCreate: true}
	result, err := runMCPToolAgainst(t, "berth_stack_create", api.handler(t), map[string]any{"server-id": "2", "name": "shop", "yes": true})
	if err != nil {
		t.Fatalf("create failed: %v stderr=%q", err, result.Stderr.Text)
	}
	if fmt.Sprint(api.posted) != "[shop]" || !strings.Contains(result.Stdout.Text, "Created stack shop at /stacks/shop") {
		t.Fatalf("posted=%v stdout=%q", api.posted, result.Stdout.Text)
	}
}

func TestStackCreateRefusesBeforePosting(t *testing.T) {
	for _, test := range []struct {
		name   string
		api    *stackCreateAPI
		reason string
	}{
		{"existing stack", &stackCreateAPI{canCreate: true, exists: true}, `stack "shop" already exists on server 2`},
		{"no permission", &stackCreateAPI{canCreate: false}, "you may not create stacks on server 2"},
	} {
		t.Run(test.name, func(t *testing.T) {
			result, err := runMCPToolAgainst(t, "berth_stack_create", test.api.handler(t), map[string]any{"server-id": "2", "name": "shop", "yes": true})
			if err == nil || len(test.api.posted) != 0 || !strings.Contains(result.Stderr.Text, test.reason) {
				t.Fatalf("err=%v posted=%v stderr=%q", err, test.api.posted, result.Stderr.Text)
			}
		})
	}
}

func TestStackCreateReportsTheServerReason(t *testing.T) {
	result, err := runMCPToolAgainst(t, "berth_stack_create", func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/can-create"):
			jsonReply(w, `{"success":true,"data":{"canCreate":true}}`)
		case r.Method == http.MethodGet:
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusNotFound)
			fmt.Fprint(w, `{"success":false,"data":{},"error":{"code":"not_found","message":"Not Found"}}`)
		default:
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusForbidden)
			fmt.Fprint(w, `{"success":false,"data":{},"error":{"code":"forbidden","message":"stacks.create required for pattern matching 'shop'"}}`)
		}
	}, map[string]any{"server-id": "2", "name": "shop", "yes": true})
	if err == nil || !strings.Contains(result.Stderr.Text, "stacks.create required for pattern matching 'shop'") {
		t.Fatalf("server reason missing: err=%v stderr=%q", err, result.Stderr.Text)
	}
}
