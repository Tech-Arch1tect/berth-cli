package cmd

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Tech-Arch1tect/berth-cli/pkg/config"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func runMCPToolAgainst(t *testing.T, toolName string, handler http.HandlerFunc, input map[string]any) (mcpExecutionResult, error) {
	t.Helper()
	api := httptest.NewServer(withServerVersion(handler))
	t.Cleanup(api.Close)
	t.Setenv("BERTH_MCP_TEST_CHILD", "1")
	executor, err := newMCPExecutor(&config.Config{Server: api.URL, APIKey: "stub-test-key"})
	if err != nil {
		t.Fatal(err)
	}
	commands, err := collectMCPCommands(rootCmd)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	server := mcp.NewServer(&mcp.Implementation{Name: "berth-cli", Version: "test"}, nil)
	if err := registerMCPTools(server, commands, executor, ctx); err != nil {
		t.Fatal(err)
	}
	serverTransport, clientTransport := mcp.NewInMemoryTransports()
	if _, err := server.Connect(ctx, serverTransport, nil); err != nil {
		t.Fatal(err)
	}
	session, err := mcp.NewClient(&mcp.Implementation{Name: "test-client", Version: "test"}, nil).Connect(ctx, clientTransport, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	result, err := session.CallTool(ctx, &mcp.CallToolParams{Name: toolName, Arguments: input})
	if err != nil {
		t.Fatal(err)
	}
	encoded := []byte(nil)
	if text, ok := result.Content[0].(*mcp.TextContent); ok && !result.IsError {
		encoded = []byte(text.Text)
	} else if encoded, err = json.Marshal(result.StructuredContent); err != nil {
		t.Fatal(err)
	}
	var output mcpExecutionResult
	decoder := json.NewDecoder(bytes.NewReader(encoded))
	decoder.UseNumber()
	if result.StructuredContent != nil {
		if err := decoder.Decode(&output); err != nil {
			t.Fatalf("decoding tool result %s: %v", encoded, err)
		}
	}
	if result.IsError {
		text, _ := result.Content[0].(*mcp.TextContent)
		if text == nil {
			return output, errors.New("tool call failed")
		}
		return output, errors.New(text.Text)
	}
	return output, nil
}

func vulnFixture(id, severity string, cvss float64, pkg, image string) string {
	return fmt.Sprintf(`{"id":1,"scan_id":10,"created_at":"2026-11-27T09:00:00Z","updated_at":"2026-11-27T09:00:00Z","vulnerability_id":%q,"severity":%q,"cvss":%g,"package":%q,"installed_version":"1.0","fixed_version":"1.1","image_name":%q,"description":"desc","raw_match":"{\"huge\":\"grype blob\"}"}`, id, severity, cvss, pkg, image)
}

func scanFixture(id int, stack, status string, vulnerabilities ...string) string {
	return fmt.Sprintf(`{"id":%d,"server_id":1,"stack_name":%q,"agent_scan_id":"a","status":%q,"total_images":2,"scanned_images":2,"poll_failures":0,"full_coverage":true,"started_at":"2026-11-27T09:00:00Z","created_at":"2026-11-27T09:00:00Z","updated_at":"2026-11-27T09:00:00Z","service_images":[{"id":1,"scan_id":%d,"service_name":"web","image_name":"nginx:1","created_at":"2026-11-27T09:00:00Z","updated_at":"2026-11-27T09:00:00Z"}],"vulnerabilities":[%s]}`, id, stack, status, id, strings.Join(vulnerabilities, ","))
}

func jsonReply(w http.ResponseWriter, body string) {
	w.Header().Set("Content-Type", "application/json")
	fmt.Fprint(w, body)
}

var mixedFindings = []string{
	vulnFixture("CVE-LOW", "Low", 3, "zlib", "nginx:1"),
	vulnFixture("CVE-CRIT-A", "Critical", 9.1, "openssl", "nginx:1"),
	vulnFixture("CVE-HIGH", "High", 7.5, "openssl", "redis:7"),
	vulnFixture("CVE-CRIT-B", "Critical", 9.8, "libc6", "nginx:1"),
	vulnFixture("CVE-UNK", "Unknown", 0, "openssl", "nginx:1"),
}

func findingIDs(t *testing.T, value any) []string {
	t.Helper()
	findings, ok := value.([]any)
	if !ok {
		t.Fatalf("findings missing: %#v", value)
	}
	ids := []string{}
	for _, finding := range findings {
		entry := finding.(map[string]any)
		if _, leaked := entry["raw_match"]; leaked {
			t.Fatalf("raw match passed through: %#v", entry)
		}
		ids = append(ids, entry["vulnerability_id"].(string))
	}
	return ids
}

func TestVulnscanShowOrdersFiltersAndCounts(t *testing.T) {
	for _, test := range []struct {
		name    string
		input   map[string]any
		ids     []string
		matched string
	}{
		{"everything, most severe first", map[string]any{}, []string{"CVE-CRIT-B", "CVE-CRIT-A", "CVE-HIGH", "CVE-LOW", "CVE-UNK"}, "5"},
		{"minimum severity", map[string]any{"severity": "high"}, []string{"CVE-CRIT-B", "CVE-CRIT-A", "CVE-HIGH"}, "3"},
		{"package and image", map[string]any{"package": "OPENSSL", "image": "nginx"}, []string{"CVE-CRIT-A", "CVE-UNK"}, "2"},
		{"limit", map[string]any{"limit": float64(2)}, []string{"CVE-CRIT-B", "CVE-CRIT-A"}, "5"},
	} {
		t.Run(test.name, func(t *testing.T) {
			var requested string
			test.input["server-id"], test.input["stack"] = "1", "web"
			result, err := runMCPToolAgainst(t, "berth_vulnscan_show", func(w http.ResponseWriter, r *http.Request) {
				requested = r.URL.Path
				jsonReply(w, `{"success":true,"data":{"scan":`+scanFixture(10, "web", "completed", mixedFindings...)+`,"summary":null}}`)
			}, test.input)
			if err != nil {
				t.Fatalf("show failed: %v stderr=%q", err, result.Stderr.Text)
			}
			if requested != "/api/v1/servers/1/stacks/web/vulnscan" {
				t.Fatalf("requested %s", requested)
			}
			data := result.Data.(map[string]any)
			if got := findingIDs(t, data["findings"]); strings.Join(got, ",") != strings.Join(test.ids, ",") {
				t.Fatalf("findings = %v, want %v", got, test.ids)
			}
			if fmt.Sprint(data["matched"]) != test.matched || fmt.Sprint(data["shown"]) != fmt.Sprint(len(test.ids)) {
				t.Fatalf("matched=%v shown=%v", data["matched"], data["shown"])
			}
			summary := data["summary"].(map[string]any)
			if fmt.Sprintln(summary["critical"], summary["high"], summary["medium"], summary["low"], summary["negligible"], summary["unknown"], summary["total"]) != "2 1 0 1 0 1 5\n" {
				t.Fatalf("summary counts the filtered findings or is wrong: %#v", summary)
			}
			if scan := data["scan"].(map[string]any); fmt.Sprint(scan["id"]) != "10" || fmt.Sprint(scan["services"]) != "[web]" {
				t.Fatalf("scan = %#v", scan)
			}
		})
	}
}

func TestVulnscanShowHasNoCountsBeforeCompletion(t *testing.T) {
	result, err := runMCPToolAgainst(t, "berth_vulnscan_show", func(w http.ResponseWriter, r *http.Request) {
		jsonReply(w, `{"success":true,"data":{"scan":`+scanFixture(10, "web", "running")+`,"summary":null}}`)
	}, map[string]any{"server-id": "1", "stack": "web"})
	if err != nil {
		t.Fatalf("show failed: %v", err)
	}
	if summary, present := result.Data.(map[string]any)["summary"]; !present || summary != nil {
		t.Fatalf("running scan reported counts: %#v", result.Data)
	}
}

func TestVulnscanShowRefusesAScanOfAnotherStack(t *testing.T) {
	var requested string
	result, err := runMCPToolAgainst(t, "berth_vulnscan_show", func(w http.ResponseWriter, r *http.Request) {
		requested = r.URL.Path
		jsonReply(w, `{"success":true,"data":{"scan":`+scanFixture(3, "other", "completed", mixedFindings...)+`}}`)
	}, map[string]any{"server-id": "1", "stack": "web", "scan-id": float64(3)})
	if requested != "/api/v1/vulnscan/3" {
		t.Fatalf("requested %s", requested)
	}
	if err == nil || result.Data != nil || !strings.Contains(result.Stderr.Text, "does not belong") || strings.Contains(result.Stdout.Text, "CVE-") {
		t.Fatalf("scan of another stack shown: err=%v stdout=%q stderr=%q", err, result.Stdout.Text, result.Stderr.Text)
	}
}

func TestVulnscanShowReportsTheServerReason(t *testing.T) {
	result, err := runMCPToolAgainst(t, "berth_vulnscan_show", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusNotFound)
		fmt.Fprint(w, `{"success":false,"data":{},"error":{"code":"not_found","message":"no scans found for stack"}}`)
	}, map[string]any{"server-id": "1", "stack": "web"})
	if err == nil || !strings.Contains(result.Stderr.Text, "no scans found for stack") {
		t.Fatalf("server reason missing: err=%v stderr=%q", err, result.Stderr.Text)
	}
}

func TestVulnscanHistoryKeepsMissingCountsMissing(t *testing.T) {
	result, err := runMCPToolAgainst(t, "berth_vulnscan_history", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/servers/1/stacks/web/vulnscan/history" {
			http.NotFound(w, r)
			return
		}
		jsonReply(w, `{"success":true,"data":{"page":1,"page_size":25,"total":40,"scans":[{"scan":`+scanFixture(12, "web", "failed")+`},{"scan":`+scanFixture(11, "web", "completed")+`,"summary":{"critical":1,"high":2,"medium":0,"low":0,"negligible":0,"unknown":0,"total":3}}]}}`)
	}, map[string]any{"server-id": "1", "stack": "web"})
	if err != nil {
		t.Fatalf("history failed: %v stderr=%q", err, result.Stderr.Text)
	}
	data := result.Data.(map[string]any)
	scans := data["scans"].([]any)
	if fmt.Sprint(data["total"]) != "40" || len(scans) != 2 {
		t.Fatalf("history = %#v", data)
	}
	failed, completed := scans[0].(map[string]any), scans[1].(map[string]any)
	if fmt.Sprint(failed["id"]) != "12" || failed["summary"] != nil {
		t.Fatalf("failed scan = %#v", failed)
	}
	if summary := completed["summary"].(map[string]any); fmt.Sprintln(summary["critical"], summary["total"]) != "1 3\n" {
		t.Fatalf("completed scan summary = %#v", completed["summary"])
	}
	if _, leaked := completed["vulnerabilities"]; leaked {
		t.Fatalf("history includes findings: %#v", completed)
	}
}

func TestVulnscanShowCountsAPartialScanAndNamesFailedImages(t *testing.T) {
	partial := strings.Replace(scanFixture(10, "web", "partial", mixedFindings...), `"vulnerabilities"`, `"failed_images":[{"id":1,"scan_id":10,"image_name":"registry:2","status":"failed","error":"scan failed: exit status 1","created_at":"2026-11-27T09:00:00Z","updated_at":"2026-11-27T09:00:00Z"}],"vulnerabilities"`, 1)
	result, err := runMCPToolAgainst(t, "berth_vulnscan_show", func(w http.ResponseWriter, r *http.Request) {
		jsonReply(w, `{"success":true,"data":{"scan":`+partial+`,"summary":null}}`)
	}, map[string]any{"server-id": "1", "stack": "web"})
	if err != nil {
		t.Fatalf("show failed: %v stderr=%q", err, result.Stderr.Text)
	}
	data := result.Data.(map[string]any)
	summary, _ := data["summary"].(map[string]any)
	scan := data["scan"].(map[string]any)
	if fmt.Sprint(summary["total"]) != "5" || fmt.Sprint(scan["failed_images"]) != "[map[error:scan failed: exit status 1 image:registry:2]]" {
		t.Fatalf("summary=%v failed_images=%v", data["summary"], scan["failed_images"])
	}
}

func TestVulnscanHistoryPagesAndReportsWhatTheServerApplied(t *testing.T) {
	var query string
	result, err := runMCPToolAgainst(t, "berth_vulnscan_history", func(w http.ResponseWriter, r *http.Request) {
		query = r.URL.RawQuery
		jsonReply(w, `{"success":true,"data":{"page":2,"page_size":100,"total":140,"scans":[{"scan":`+scanFixture(12, "web", "failed")+`}]}}`)
	}, map[string]any{"server-id": "1", "stack": "web", "page": float64(2), "page-size": float64(500)})
	if err != nil {
		t.Fatalf("history failed: %v stderr=%q", err, result.Stderr.Text)
	}
	data := result.Data.(map[string]any)
	if query != "page=2&page_size=500" || fmt.Sprintln(data["page"], data["page_size"], data["total"]) != "2 100 140\n" {
		t.Fatalf("query=%q data=%v", query, data)
	}
	result, err = runMCPToolAgainst(t, "berth_vulnscan_history", func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("requested %s despite an invalid page", r.URL)
	}, map[string]any{"server-id": "1", "stack": "web", "page": float64(0)})
	if err == nil || !strings.Contains(result.Stderr.Text, "at least 1") {
		t.Fatalf("page 0 accepted: err=%v stderr=%q", err, result.Stderr.Text)
	}
}

func TestVulnscanCompareOrdersAndLimitsNewAndFixed(t *testing.T) {
	var requested string
	result, err := runMCPToolAgainst(t, "berth_vulnscan_compare", func(w http.ResponseWriter, r *http.Request) {
		requested = r.URL.Path
		jsonReply(w, `{"success":true,"data":{"comparison":{"base_scan":`+scanFixture(4, "web", "completed")+`,"compare_scan":`+scanFixture(9, "web", "completed")+
			`,"same_scope":false,"scanner_db_differs":true,"base_only_images":["redis:6"],"compare_only_images":null,"common_images":[],"service_names":["web"],"unchanged_count":7,"new_vulnerabilities":[`+
			strings.Join(mixedFindings, ",")+`],"fixed_vulnerabilities":[`+mixedFindings[0]+`]}}}`)
	}, map[string]any{"base-scan-id": "4", "compare-scan-id": "9", "limit": float64(2)})
	if err != nil {
		t.Fatalf("compare failed: %v stderr=%q", err, result.Stderr.Text)
	}
	if requested != "/api/v1/vulnscan/compare/4/9" {
		t.Fatalf("requested %s", requested)
	}
	data := result.Data.(map[string]any)
	if got := findingIDs(t, data["new"]); strings.Join(got, ",") != "CVE-CRIT-B,CVE-CRIT-A" {
		t.Fatalf("new = %v", got)
	}
	if got := findingIDs(t, data["fixed"]); strings.Join(got, ",") != "CVE-LOW" {
		t.Fatalf("fixed = %v", got)
	}
	if fmt.Sprintln(data["new_count"], data["fixed_count"], data["unchanged_count"], data["same_scope"], data["scanner_db_differs"]) != "5 1 7 false true\n" {
		t.Fatalf("comparison facts lost: %#v", data)
	}
	if images, ok := data["compare_only_images"].([]any); !ok || len(images) != 0 {
		t.Fatalf("compare_only_images = %#v", data["compare_only_images"])
	}
}

func TestVulnscanCompareRejectsInvalidScanIDsBeforeAnyRequest(t *testing.T) {
	requests := 0
	result, err := runMCPToolAgainst(t, "berth_vulnscan_compare", func(w http.ResponseWriter, r *http.Request) {
		requests++
	}, map[string]any{"base-scan-id": "0", "compare-scan-id": "9"})
	if err == nil || requests != 0 || !strings.Contains(result.Stderr.Text, "invalid scan ID") {
		t.Fatalf("invalid scan ID accepted: err=%v requests=%d stderr=%q", err, requests, result.Stderr.Text)
	}
}

func TestVulnscanStartSendsTheChosenServices(t *testing.T) {
	for _, test := range []struct {
		name     string
		input    map[string]any
		services []string
	}{
		{"whole stack", map[string]any{}, nil},
		{"chosen services", map[string]any{"services": []any{"web", "worker"}}, []string{"web", "worker"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			var method, path string
			var body struct {
				Services []string `json:"services"`
			}
			test.input["server-id"], test.input["stack"] = "1", "web"
			result, err := runMCPToolAgainst(t, "berth_vulnscan_start", func(w http.ResponseWriter, r *http.Request) {
				method, path = r.Method, r.URL.Path
				raw, _ := io.ReadAll(r.Body)
				if err := json.Unmarshal(raw, &body); err != nil {
					t.Errorf("request body %q: %v", raw, err)
				}
				jsonReply(w, `{"success":true,"data":{"scan":`+scanFixture(13, "web", "pending")+`}}`)
			}, test.input)
			if err != nil {
				t.Fatalf("start failed: %v stderr=%q", err, result.Stderr.Text)
			}
			if method != http.MethodPost || path != "/api/v1/servers/1/stacks/web/vulnscan" {
				t.Fatalf("request = %s %s", method, path)
			}
			if fmt.Sprint(body.Services) != fmt.Sprint(test.services) {
				t.Fatalf("services = %v, want %v", body.Services, test.services)
			}
			if scan := result.Data.(map[string]any); fmt.Sprint(scan["id"]) != "13" || scan["status"] != "pending" {
				t.Fatalf("scan = %#v", scan)
			}
		})
	}
}
