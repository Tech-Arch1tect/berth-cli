package cmd

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
)

const stackImageFixture = `{"container_name":"web-app-1","image_id":"sha256:abc","image_name":"nginx:1","image_info":{"architecture":"amd64","os":"linux","size":9007199254740993,"virtual_size":1,"author":"","created":"2026-11-01T00:00:00Z","docker_version":"","config":{"env":["A=1"],"cmd":["nginx"]},"rootfs":{"type":"layers","layers":["sha256:l1"]},"repo_tags":["nginx:1"]},"image_history":[{"id":"sha256:l1","created":1793491200,"created_by":"ADD","size":1,"comment":""}]}`

func TestStackCommandsRequestTheirRouteAndKeepFields(t *testing.T) {
	for _, test := range []struct {
		tool, route, body string
		check             func(data map[string]any) string
	}{
		{"berth_stack_images", "images", `{"images":[` + stackImageFixture + `]}`, func(data map[string]any) string {
			image := data["images"].([]any)[0].(map[string]any)
			info := image["image_info"].(map[string]any)
			history := image["image_history"].([]any)
			return fmt.Sprintln(image["container_name"], info["size"], len(history))
		}},
		{"berth_stack_networks", "networks", `{"networks":[{"name":"default","driver":"bridge","exists":true,"ipam":{"config":[{"subnet":"10.0.0.0/24"}]},"containers":{"c1":{"name":"web-app-1","ipv4_address":"10.0.0.2/24"}}}]}`, func(data map[string]any) string {
			network := data["networks"].([]any)[0].(map[string]any)
			endpoint := network["containers"].(map[string]any)["c1"].(map[string]any)
			return fmt.Sprintln(network["name"], network["exists"], endpoint["ipv4_address"])
		}},
		{"berth_stack_volumes", "volumes", `{"volumes":[{"name":"web_data","exists":false,"used_by":[{"container_name":"web-db-1","service_name":"db","mounts":[{"type":"volume","source":"web_data","target":"/var/lib/data"}]}]}]}`, func(data map[string]any) string {
			volume := data["volumes"].([]any)[0].(map[string]any)
			mount := volume["used_by"].([]any)[0].(map[string]any)["mounts"].([]any)[0].(map[string]any)
			return fmt.Sprintln(volume["name"], volume["exists"], mount["target"])
		}},
		{"berth_stack_permissions", "permissions", `{"permissions":["stacks.read","files.write"]}`, func(data map[string]any) string {
			return fmt.Sprintln(data["permissions"])
		}},
	} {
		t.Run(test.route, func(t *testing.T) {
			var requested string
			result, err := runMCPToolAgainst(t, test.tool, func(w http.ResponseWriter, r *http.Request) {
				requested = r.URL.Path
				jsonReply(w, `{"success":true,"data":`+test.body+`}`)
			}, map[string]any{"server-id": "3", "stack": "web"})
			if err != nil {
				t.Fatalf("%s failed: %v stderr=%q", test.tool, err, result.Stderr.Text)
			}
			if requested != "/api/v1/servers/3/stacks/web/"+test.route {
				t.Fatalf("requested %s", requested)
			}
			got := test.check(result.Data.(map[string]any))
			want := map[string]string{
				"images":      "web-app-1 9007199254740993 1\n",
				"networks":    "default true 10.0.0.2/24\n",
				"volumes":     "web_data false /var/lib/data\n",
				"permissions": "[stacks.read files.write]\n",
			}[test.route]
			if got != want {
				t.Fatalf("data = %q, want %q", got, want)
			}
		})
	}
}

func TestStackCommandsReportStoppedStacksAsEmptyLists(t *testing.T) {
	for _, test := range []struct{ tool, key, body string }{
		{"berth_stack_images", "images", `{"images":null}`},
		{"berth_stack_networks", "networks", `{"networks":null}`},
		{"berth_stack_volumes", "volumes", `{}`},
		{"berth_stack_permissions", "permissions", `{"permissions":null}`},
	} {
		t.Run(test.key, func(t *testing.T) {
			result, err := runMCPToolAgainst(t, test.tool, func(w http.ResponseWriter, r *http.Request) {
				jsonReply(w, `{"success":true,"data":`+test.body+`}`)
			}, map[string]any{"server-id": "3", "stack": "web"})
			if err != nil {
				t.Fatalf("%s failed: %v stderr=%q", test.tool, err, result.Stderr.Text)
			}
			if list, ok := result.Data.(map[string]any)[test.key].([]any); !ok || len(list) != 0 {
				t.Fatalf("data = %#v", result.Data)
			}
		})
	}
}

func TestStackCommandsReportTheServerReason(t *testing.T) {
	result, err := runMCPToolAgainst(t, "berth_stack_volumes", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusForbidden)
		fmt.Fprint(w, `{"success":false,"data":{},"error":{"code":"forbidden","message":"stacks.read required"}}`)
	}, map[string]any{"server-id": "3", "stack": "web"})
	if err == nil || result.Data != nil || !strings.Contains(result.Stderr.Text, "stacks.read required") {
		t.Fatalf("server reason missing: err=%v stderr=%q", err, result.Stderr.Text)
	}
}

const stackEnvFixture = `{"success":true,"data":{"services":{"app":[{"variables":[{"key":"API_TOKEN","value":"***","is_sensitive":true,"source":"compose","is_from_container":false},{"key":"MODE","value":"prod","is_sensitive":false,"source":"runtime","is_from_container":true}]}],"db":[{"variables":[{"key":"PGDATA","value":"/data","is_sensitive":false,"source":"compose","is_from_container":false}]}]}}}`

func TestStackEnvSendsUnmaskOnlyWhenAsked(t *testing.T) {
	for _, test := range []struct {
		name   string
		input  map[string]any
		unmask string
	}{
		{"masked by default", map[string]any{}, ""},
		{"unmask", map[string]any{"unmask": true}, "true"},
	} {
		t.Run(test.name, func(t *testing.T) {
			var path, unmask string
			test.input["server-id"], test.input["stack"] = "3", "web"
			result, err := runMCPToolAgainst(t, "berth_stack_env", func(w http.ResponseWriter, r *http.Request) {
				path, unmask = r.URL.Path, r.URL.Query().Get("unmask")
				jsonReply(w, stackEnvFixture)
			}, test.input)
			if err != nil {
				t.Fatalf("env failed: %v stderr=%q", err, result.Stderr.Text)
			}
			if path != "/api/v1/servers/3/stacks/web/environment" || unmask != test.unmask {
				t.Fatalf("request path=%s unmask=%q", path, unmask)
			}
			services := result.Data.(map[string]any)["services"].(map[string]any)
			token := services["app"].([]any)[0].(map[string]any)["variables"].([]any)[0].(map[string]any)
			if len(services) != 2 || token["value"] != "***" || token["is_sensitive"] != true {
				t.Fatalf("services = %#v", services)
			}
		})
	}
}

func TestStackEnvFiltersToOneService(t *testing.T) {
	result, err := runMCPToolAgainst(t, "berth_stack_env", func(w http.ResponseWriter, r *http.Request) {
		jsonReply(w, stackEnvFixture)
	}, map[string]any{"server-id": "3", "stack": "web", "service": "db"})
	if err != nil {
		t.Fatalf("env failed: %v stderr=%q", err, result.Stderr.Text)
	}
	services := result.Data.(map[string]any)["services"].(map[string]any)
	if _, other := services["app"]; len(services) != 1 || other {
		t.Fatalf("services = %#v", services)
	}

	result, err = runMCPToolAgainst(t, "berth_stack_env", func(w http.ResponseWriter, r *http.Request) {
		jsonReply(w, stackEnvFixture)
	}, map[string]any{"server-id": "3", "stack": "web", "service": "cache"})
	if err == nil || result.Data != nil || !strings.Contains(result.Stderr.Text, `service "cache" has no environment`) {
		t.Fatalf("unknown service accepted: err=%v stderr=%q", err, result.Stderr.Text)
	}
}

func TestStackEnvReportsTheServerReasonForUnmasking(t *testing.T) {
	result, err := runMCPToolAgainst(t, "berth_stack_env", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusForbidden)
		fmt.Fprint(w, `{"success":false,"data":{},"error":{"code":"forbidden","message":"cannot access this stack"}}`)
	}, map[string]any{"server-id": "3", "stack": "web", "unmask": true})
	if err == nil || result.Data != nil || !strings.Contains(result.Stderr.Text, "cannot access this stack") {
		t.Fatalf("server reason missing: err=%v stderr=%q", err, result.Stderr.Text)
	}
}
