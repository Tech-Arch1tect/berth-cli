package cmd

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
)

const runningOperationFixture = `{"id":9,"operation_id":"op-running","server_id":2,"server_name":"edge","stack_name":"web","command":"pull","user_id":1,"user_name":"test","trigger_source":"manual","is_incomplete":true,"formatted_date":"2026-11-28 10:00:00","message_count":3,"start_time":"2026-11-28T10:00:00Z","last_message_at":"2026-11-28T10:00:05Z","created_at":"2026-11-28T10:00:00Z","updated_at":"2026-11-28T10:00:05Z"}`

func TestOperationsRunningListsCallerOperationsInHistoryShape(t *testing.T) {
	var requested string
	result, err := runMCPToolAgainst(t, "berth_operations_running", func(w http.ResponseWriter, r *http.Request) {
		requested = r.URL.Path
		jsonReply(w, `{"success":true,"data":{"operations":[`+runningOperationFixture+`]}}`)
	}, map[string]any{})
	if err != nil {
		t.Fatalf("running failed: %v stderr=%q", err, result.Stderr.Text)
	}
	operations := result.Data.(map[string]any)["operations"].([]any)
	operation := operations[0].(map[string]any)
	if requested != "/api/v1/running-operations" || len(operations) != 1 ||
		fmt.Sprintln(operation["operation_id"], operation["server_name"], operation["stack_name"], operation["command"], operation["completion"]) != "op-running edge web pull incomplete\n" {
		t.Fatalf("request %s operations %#v", requested, operations)
	}
	if _, leaked := operation["user_name"]; leaked {
		t.Fatalf("running operation not in history shape: %#v", operation)
	}
}

func TestOperationsRunningReportsNoneAsAnEmptyList(t *testing.T) {
	result, err := runMCPToolAgainst(t, "berth_operations_running", func(w http.ResponseWriter, r *http.Request) {
		jsonReply(w, `{"success":true,"data":{"operations":[]}}`)
	}, map[string]any{})
	if err != nil {
		t.Fatalf("running failed: %v", err)
	}
	if operations, ok := result.Data.(map[string]any)["operations"].([]any); !ok || len(operations) != 0 {
		t.Fatalf("data = %#v", result.Data)
	}
}

func TestOperationsStatsReturnsEveryCount(t *testing.T) {
	var requested string
	result, err := runMCPToolAgainst(t, "berth_operations_stats", func(w http.ResponseWriter, r *http.Request) {
		requested = r.URL.Path
		jsonReply(w, `{"success":true,"data":{"total_operations":10,"successful_operations":6,"failed_operations":2,"incomplete_operations":2,"recent_operations":4}}`)
	}, map[string]any{})
	if err != nil {
		t.Fatalf("stats failed: %v stderr=%q", err, result.Stderr.Text)
	}
	stats := result.Data.(map[string]any)
	if requested != "/api/v1/operation-logs/stats" || fmt.Sprintln(stats["total_operations"], stats["successful_operations"], stats["failed_operations"], stats["incomplete_operations"], stats["recent_operations"]) != "10 6 2 2 4\n" {
		t.Fatalf("request %s stats %#v", requested, stats)
	}
}

func TestOperationsStatsReportsTheServerReason(t *testing.T) {
	result, err := runMCPToolAgainst(t, "berth_operations_stats", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusUnauthorized)
		fmt.Fprint(w, `{"success":false,"data":{},"error":{"code":"unauthorized","message":"api key revoked"}}`)
	}, map[string]any{})
	if err == nil || result.Data != nil || !strings.Contains(result.Stderr.Text, "api key revoked") {
		t.Fatalf("server reason missing: err=%v stderr=%q", err, result.Stderr.Text)
	}
}
