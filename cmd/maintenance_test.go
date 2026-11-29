package cmd

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
)

const maintenanceInfoFixture = `{
"system_info":{"version":"27.0","api_version":"1.46","architecture":"x86_64","os":"linux","kernel_version":"6.8","total_memory":1024,"ncpu":4,"storage_driver":"overlay2","docker_root_dir":"/var/lib/docker"},
"image_summary":{"total":{"count":3,"size":600},"unused_count":2,"images":[
 {"id":"sha256:dangling","tags":[],"size":100,"shared_size":0,"created":"2026-11-28T09:00:00Z","containers":0,"dangling":true,"unused":true,"removal":"always"},
 {"id":"sha256:oldtag","tags":["app:old"],"size":200,"shared_size":0,"created":"2026-11-28T09:00:00Z","containers":0,"dangling":false,"unused":true,"removal":"with_all"},
 {"id":"sha256:running","tags":["app:new"],"size":300,"shared_size":0,"created":"2026-11-28T09:00:00Z","containers":1,"dangling":false,"unused":false,"removal":"never"}]},
"container_summary":{"total":{"count":1,"size":10},"running_count":0,"containers":[
 {"id":"c-exited","name":"web-old","image":"app:old","state":"exited","status":"Exited (0)","created":"2026-11-28T09:00:00Z","size":10,"labels":{},"removal":"always"}]},
"volume_summary":{"total":{"count":1,"size":50},"unused":{"count":1,"size":50},"volumes":[
 {"name":"web_data","driver":"local","mountpoint":"/v","created":"2026-11-28T09:00:00Z","size":50,"labels":{},"anonymous":false,"unused":true,"removal":"with_all"}]},
"network_summary":{"total_count":1,"unused_count":1,"networks":[
 {"id":"n-spare","name":"spare","driver":"bridge","scope":"local","created":"2026-11-28T09:00:00Z","internal":false,"labels":{},"unused":true,"subnet":"","removal":"always"}]},
"build_cache_summary":{"total":{"count":1,"size":70},"cache":[
 {"id":"bc-1","type":"regular","description":"RUN make","size":70,"created":"2026-11-28T09:00:00Z","last_used":null,"usage_count":1,"in_use":false,"shared":false,"removal":"always"}]},
"system_cleanup_covers":["images","containers","networks","build_cache"],
"last_updated":"2026-11-28T09:00:00Z"}`

type maintenanceAPI struct {
	prunes  []string
	deletes []string
}

func (api *maintenanceAPI) handler(t *testing.T) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		const prefix = "/api/v1/servers/1/maintenance/"
		body, _ := io.ReadAll(r.Body)
		switch {
		case r.Method == http.MethodGet && r.URL.Path == prefix+"info":
			jsonReply(w, `{"success":true,"data":`+maintenanceInfoFixture+`}`)
		case r.Method == http.MethodGet && r.URL.Path == prefix+"permissions":
			jsonReply(w, `{"success":true,"data":{"maintenance":{"read":true,"write":false}}}`)
		case r.Method == http.MethodPost && r.URL.Path == prefix+"prune":
			api.prunes = append(api.prunes, compactJSON(t, body))
			jsonReply(w, `{"success":true,"data":{"type":"images","items_deleted":["sha256:dangling"],"space_reclaimed":100}}`)
		case r.Method == http.MethodDelete && r.URL.Path == prefix+"resource":
			api.deletes = append(api.deletes, compactJSON(t, body))
			jsonReply(w, `{"success":true,"data":{"type":"network","id":"n-spare","success":true}}`)
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
			http.NotFound(w, r)
		}
	}
}

func compactJSON(t *testing.T, body []byte) string {
	var decoded map[string]any
	if err := json.Unmarshal(body, &decoded); err != nil {
		t.Errorf("body %q: %v", body, err)
	}
	encoded, _ := json.Marshal(decoded)
	return string(encoded)
}

func maintenanceInput(extra map[string]any) map[string]any {
	input := map[string]any{"server-id": "1"}
	for key, value := range extra {
		input[key] = value
	}
	return input
}

func TestMaintenanceInfoSummarisesAndListsOneType(t *testing.T) {
	api := &maintenanceAPI{}
	result, err := runMCPToolAgainst(t, "berth_maintenance_info", api.handler(t), maintenanceInput(nil))
	if err != nil {
		t.Fatalf("info failed: %v stderr=%q", err, result.Stderr.Text)
	}
	data, _ := result.Data.(map[string]any)
	totals, _ := data["totals"].(map[string]any)
	if fmt.Sprint(totals["images"]) != "map[count:3 size:600]" || fmt.Sprint(totals["networks"]) != "map[count:1 size:0]" || strings.Contains(result.Stdout.Text, "sha256:") {
		t.Fatalf("summary data=%v", result.Data)
	}

	result, err = runMCPToolAgainst(t, "berth_maintenance_info", api.handler(t), maintenanceInput(map[string]any{"type": "images"}))
	if err != nil {
		t.Fatalf("listing failed: %v stderr=%q", err, result.Stderr.Text)
	}
	rows, _ := result.Data.([]any)
	if len(rows) != 3 || fmt.Sprint(rows[1]) != "map[id:sha256:oldtag name:app:old removal:with_all size:200 state:unused]" {
		t.Fatalf("rows=%v", rows)
	}
}

func TestMaintenancePrunePreviewListsExactlyWhatIsRemoved(t *testing.T) {
	for _, test := range []struct {
		name     string
		input    map[string]any
		want     []string
		excluded []string
	}{
		{"images", map[string]any{"type": "images"}, []string{"images: 1", "sha256:dangling"}, []string{"sha256:oldtag", "sha256:running"}},
		{"images with all", map[string]any{"type": "images", "all": true}, []string{"images: 2", "sha256:dangling", "sha256:oldtag"}, []string{"sha256:running"}},
		{"system", map[string]any{"type": "system"}, []string{"images: 1", "containers: 1", "networks: 1", "build-cache: 1", "c-exited", "bc-1"}, []string{"volumes", "web_data"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			api := &maintenanceAPI{}
			result, err := runMCPToolAgainst(t, "berth_maintenance_prune", api.handler(t), maintenanceInput(test.input))
			if err != nil {
				t.Fatalf("preview failed: %v stderr=%q", err, result.Stderr.Text)
			}
			for _, want := range test.want {
				if !strings.Contains(result.Stdout.Text, want) {
					t.Fatalf("missing %q in %q", want, result.Stdout.Text)
				}
			}
			for _, excluded := range test.excluded {
				if strings.Contains(result.Stdout.Text, excluded) {
					t.Fatalf("unexpected %q in %q", excluded, result.Stdout.Text)
				}
			}
			if len(api.prunes) != 0 {
				t.Fatalf("preview pruned %v", api.prunes)
			}
		})
	}
}

func TestMaintenancePruneAppliesWithYes(t *testing.T) {
	api := &maintenanceAPI{}
	result, err := runMCPToolAgainst(t, "berth_maintenance_prune", api.handler(t), maintenanceInput(map[string]any{"type": "images", "all": true, "yes": true}))
	if err != nil {
		t.Fatalf("prune failed: %v stderr=%q", err, result.Stderr.Text)
	}
	if fmt.Sprint(api.prunes) != `[{"all":true,"type":"images"}]` || !strings.Contains(result.Stdout.Text, "Removed 1 item(s), reclaiming 100 bytes.") {
		t.Fatalf("prunes=%v stdout=%q", api.prunes, result.Stdout.Text)
	}
}

func TestMaintenancePruneRefusesVolumesThroughMCP(t *testing.T) {
	api := &maintenanceAPI{}
	result, err := runMCPToolAgainst(t, "berth_maintenance_prune", api.handler(t), maintenanceInput(map[string]any{"type": "volumes", "yes": true}))
	if err == nil || len(api.prunes) != 0 || !strings.Contains(result.Stderr.Text, "not available through MCP") {
		t.Fatalf("err=%v prunes=%v stderr=%q", err, api.prunes, result.Stderr.Text)
	}
}

func TestMaintenanceDeleteFindsTheItemFirst(t *testing.T) {
	api := &maintenanceAPI{}
	result, err := runMCPToolAgainst(t, "berth_maintenance_delete", api.handler(t), maintenanceInput(map[string]any{"type": "network", "id": "spare"}))
	if err != nil || len(api.deletes) != 0 || !strings.Contains(result.Stdout.Text, "Removes network n-spare spare (unused, 0 bytes) from server 1.") {
		t.Fatalf("preview err=%v deletes=%v stdout=%q", err, api.deletes, result.Stdout.Text)
	}
	result, err = runMCPToolAgainst(t, "berth_maintenance_delete", api.handler(t), maintenanceInput(map[string]any{"type": "volume", "id": "web_data", "yes": true}))
	if err != nil || fmt.Sprint(api.deletes) != `[{"id":"web_data","type":"volume"}]` {
		t.Fatalf("delete err=%v deletes=%v stderr=%q", err, api.deletes, result.Stderr.Text)
	}
	api.deletes = nil
	result, err = runMCPToolAgainst(t, "berth_maintenance_delete", api.handler(t), maintenanceInput(map[string]any{"type": "network", "id": "spare", "yes": true}))
	if err != nil || fmt.Sprint(api.deletes) != `[{"id":"n-spare","type":"network"}]` {
		t.Fatalf("delete by name err=%v deletes=%v stderr=%q", err, api.deletes, result.Stderr.Text)
	}
	api.deletes = nil
	result, err = runMCPToolAgainst(t, "berth_maintenance_delete", api.handler(t), maintenanceInput(map[string]any{"type": "image", "id": "sha256:missing", "yes": true}))
	if err == nil || len(api.deletes) != 0 || !strings.Contains(result.Stderr.Text, `server 1 has no image "sha256:missing"`) {
		t.Fatalf("unknown err=%v deletes=%v stderr=%q", err, api.deletes, result.Stderr.Text)
	}
}
