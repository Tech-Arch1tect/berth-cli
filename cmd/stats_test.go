package cmd

import (
	"fmt"
	"net/http"
	"reflect"
	"sort"
	"testing"
)

const statsFixture = `{"success":true,"data":{
"stack_name":"web","collected_at":"2026-12-05T10:00:00Z","sample_window_seconds":1.0247,
"host":{"cpu_cores":4,"memory_total_bytes":8589934592,"memory_available_bytes":4294967296,"load_1":0.51234,"load_5":null,"load_15":null},
"containers":[
{"name":"web-app-1","service_name":"app","state":"running","started_at":"2026-12-05T09:00:00Z",
 "cpu_usage_cores":0.123456,"cpu_limit_cores":0.5,"cpu_percent_of_limit":24.6912,"cpu_percent_of_host":3.08,"cpu_throttled_percent":0,
 "cpu_user_seconds":12.5,"cpu_system_seconds":1.5,
 "memory_working_set_bytes":52428800,"memory_current_bytes":60000000,"memory_anon_bytes":1,"memory_file_bytes":2,"memory_inactive_file_bytes":3,
 "memory_swap_bytes":0,"memory_peak_bytes":70000000,"memory_limit_bytes":268435456,"memory_percent_of_limit":19.5312,"memory_percent_of_host":0.61,
 "oom_kills":0,"memory_limit_hits":0,"page_faults":10,"page_major_faults":1,
 "network_rx_bytes":100,"network_tx_bytes":200,"network_rx_packets":3,"network_tx_packets":4,
 "network_rx_bytes_per_second":1234.5678,"network_tx_bytes_per_second":0,
 "block_read_bytes":5,"block_write_bytes":6,"block_read_ops":7,"block_write_ops":8,
 "block_read_bytes_per_second":0,"block_write_bytes_per_second":98765.4},
{"name":"web-worker-1","service_name":"worker","state":"exited","started_at":null,
 "cpu_usage_cores":null,"cpu_limit_cores":null,"cpu_percent_of_limit":null,"cpu_percent_of_host":null,"cpu_throttled_percent":null,
 "cpu_user_seconds":null,"cpu_system_seconds":null,
 "memory_working_set_bytes":null,"memory_current_bytes":null,"memory_anon_bytes":null,"memory_file_bytes":null,"memory_inactive_file_bytes":null,
 "memory_swap_bytes":null,"memory_peak_bytes":null,"memory_limit_bytes":null,"memory_percent_of_limit":null,"memory_percent_of_host":null,
 "oom_kills":null,"memory_limit_hits":null,"page_faults":null,"page_major_faults":null,
 "network_rx_bytes":null,"network_tx_bytes":null,"network_rx_packets":null,"network_tx_packets":null,
 "network_rx_bytes_per_second":null,"network_tx_bytes_per_second":null,
 "block_read_bytes":null,"block_write_bytes":null,"block_read_ops":null,"block_write_ops":null,
 "block_read_bytes_per_second":null,"block_write_bytes_per_second":null}
]}}`

func statsAPI(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	fmt.Fprint(w, statsFixture)
}

func keysOf(value map[string]any) []string {
	keys := make([]string, 0, len(value))
	for key := range value {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

func TestStatsSummariseEachContainer(t *testing.T) {
	result, err := runMCPToolAgainst(t, "berth_stats", statsAPI, map[string]any{"server-id": "1", "stack": "web"})
	if err != nil {
		t.Fatalf("stats failed: %v stderr=%q", err, result.Stderr.Text)
	}
	data := result.Data.(map[string]any)
	if got, want := keysOf(data), []string{"collected_at", "containers", "host", "sample_window_seconds", "stack"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("summary keys %v, want %v", got, want)
	}
	if got := fmt.Sprint(data["sample_window_seconds"]); got != "1.02" {
		t.Fatalf("sample window %s, want 1.02", got)
	}
	host := data["host"].(map[string]any)
	if got := fmt.Sprintln(host["load_1"], host["load_5"], host["cpu_cores"]); got != "0.512 <nil> 4\n" {
		t.Fatalf("host load, load 5 and cores: %s", got)
	}

	containers := data["containers"].([]any)
	app := containers[0].(map[string]any)
	wantKeys := []string{
		"container", "cpu_cores", "cpu_limit_cores", "cpu_percent_of_limit", "cpu_throttled_percent",
		"disk_read_bytes_per_second", "disk_write_bytes_per_second", "memory_bytes", "memory_limit_bytes",
		"memory_percent_of_limit", "network_rx_bytes_per_second", "network_tx_bytes_per_second", "oom_kills",
		"service", "started_at", "state",
	}
	if got := keysOf(app); !reflect.DeepEqual(got, wantKeys) {
		t.Fatalf("container keys %v, want %v", got, wantKeys)
	}
	for key, want := range map[string]string{
		"service": "app", "container": "web-app-1", "state": "running", "started_at": "2026-12-05T09:00:00Z",
		"cpu_cores": "0.123", "cpu_limit_cores": "0.5", "cpu_percent_of_limit": "24.7", "cpu_throttled_percent": "0",
		"memory_bytes": "52428800", "memory_limit_bytes": "268435456", "memory_percent_of_limit": "19.5",
		"network_rx_bytes_per_second": "1230", "network_tx_bytes_per_second": "0",
		"disk_read_bytes_per_second": "0", "disk_write_bytes_per_second": "98800", "oom_kills": "0",
	} {
		if got := fmt.Sprint(app[key]); got != want {
			t.Errorf("%s = %s, want %s", key, got, want)
		}
	}

	worker := containers[1].(map[string]any)
	for _, key := range wantKeys {
		if key == "service" || key == "container" || key == "state" {
			continue
		}
		if value, present := worker[key]; !present || value != nil {
			t.Errorf("stopped container %s = %#v, want null", key, value)
		}
	}
}

func TestStatsDetailReturnsTheFullReading(t *testing.T) {
	result, err := runMCPToolAgainst(t, "berth_stats", statsAPI, map[string]any{"server-id": "1", "stack": "web", "detail": true})
	if err != nil {
		t.Fatalf("stats failed: %v stderr=%q", err, result.Stderr.Text)
	}
	app := result.Data.(map[string]any)["containers"].([]any)[0].(map[string]any)
	if fmt.Sprintln(app["page_faults"], app["memory_swap_bytes"], app["cpu_user_seconds"], app["name"]) != "10 0 12.5 web-app-1\n" {
		t.Fatalf("detail lost fields: %#v", app)
	}
}

func TestStatsSelectsAService(t *testing.T) {
	result, err := runMCPToolAgainst(t, "berth_stats", statsAPI, map[string]any{"server-id": "1", "stack": "web", "service": "worker"})
	if err != nil {
		t.Fatalf("stats failed: %v stderr=%q", err, result.Stderr.Text)
	}
	containers := result.Data.(map[string]any)["containers"].([]any)
	if len(containers) != 1 || containers[0].(map[string]any)["container"] != "web-worker-1" {
		t.Fatalf("selected %#v", containers)
	}
}
