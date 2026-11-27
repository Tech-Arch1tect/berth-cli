package cmd

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
)

func TestServerShowKeepsAgentCertificateDetails(t *testing.T) {
	var requested string
	result, err := runMCPToolAgainst(t, "berth_server_show", func(w http.ResponseWriter, r *http.Request) {
		requested = r.URL.Path
		jsonReply(w, `{"success":true,"data":{"server":{"id":4,"name":"edge","description":"","host":"10.0.0.4","port":8080,"skip_ssl_verification":false,"is_active":true,"backups_enabled":false,"agent_cert_fingerprint":"ab12","agent_cert_expires_at":"2027-01-01T00:00:00Z","created_at":"2026-01-01T00:00:00Z","updated_at":"2026-01-01T00:00:00Z"}}}`)
	}, map[string]any{"server-id": "4"})
	if err != nil {
		t.Fatalf("show failed: %v stderr=%q", err, result.Stderr.Text)
	}
	server := result.Data.(map[string]any)["server"].(map[string]any)
	if requested != "/api/v1/servers/4" || fmt.Sprintln(server["name"], server["host"], server["agent_cert_fingerprint"], server["agent_cert_expires_at"], server["backups_enabled"]) != "edge 10.0.0.4 ab12 2027-01-01T00:00:00Z false\n" {
		t.Fatalf("request %s data %#v", requested, server)
	}
}

func TestServerStatsReturnsStackHealthCounts(t *testing.T) {
	var requested string
	result, err := runMCPToolAgainst(t, "berth_server_stats", func(w http.ResponseWriter, r *http.Request) {
		requested = r.URL.Path
		jsonReply(w, `{"success":true,"data":{"statistics":{"total_stacks":7,"healthy_stacks":5,"unhealthy_stacks":2}}}`)
	}, map[string]any{"server-id": "4"})
	if err != nil {
		t.Fatalf("stats failed: %v stderr=%q", err, result.Stderr.Text)
	}
	stats := result.Data.(map[string]any)["statistics"].(map[string]any)
	if requested != "/api/v1/servers/4/statistics" || fmt.Sprintln(stats["total_stacks"], stats["healthy_stacks"], stats["unhealthy_stacks"]) != "7 5 2\n" {
		t.Fatalf("request %s data %#v", requested, stats)
	}
}

func TestServerShowReportsAnUnknownServer(t *testing.T) {
	result, err := runMCPToolAgainst(t, "berth_server_show", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusNotFound)
		fmt.Fprint(w, `{"success":false,"data":{},"error":{"code":"not_found","message":"Server not found"}}`)
	}, map[string]any{"server-id": "99"})
	if err == nil || result.Data != nil || !strings.Contains(result.Stderr.Text, "Server not found") {
		t.Fatalf("server reason missing: err=%v stderr=%q", err, result.Stderr.Text)
	}
}
