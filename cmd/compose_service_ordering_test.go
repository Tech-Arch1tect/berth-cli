package cmd

import (
	"testing"
)

func orderingPatch(t *testing.T, tool, service string, input map[string]any) string {
	t.Helper()
	api := &secretsAPI{service: service}
	input["yes"] = true
	result, err := runMCPToolAgainst(t, tool, api.handler(t), secretsInput(input))
	if err != nil || len(api.patches) != 1 {
		t.Fatalf("%s: err=%v patches=%v stderr=%q", tool, err, api.patches, result.Stderr.Text)
	}
	return fmtJSON(api.patches[0])
}

func TestComposeSetHealthcheckWritesTheTestAndTimings(t *testing.T) {
	got := orderingPatch(t, "berth_compose_set_healthcheck", "", map[string]any{"service": "db", "test": []any{"pg_isready -U app"}, "shell": true, "interval": "10s", "retries": 5})
	want := `{"service_changes":{"db":{"healthcheck":{"interval":"10s","retries":5,"test":["CMD-SHELL","pg_isready -U app"]}}}}`
	if got != want {
		t.Fatalf("patch %s\nwant  %s", got, want)
	}
	got = orderingPatch(t, "berth_compose_set_healthcheck", "", map[string]any{"service": "db", "test": []any{"curl", "-f", "http://localhost"}})
	if want := `{"service_changes":{"db":{"healthcheck":{"test":["CMD","curl","-f","http://localhost"]}}}}`; got != want {
		t.Fatalf("patch %s\nwant  %s", got, want)
	}
}

func TestComposeRemoveHealthcheckAndSetInitSendRemovals(t *testing.T) {
	if got, want := orderingPatch(t, "berth_compose_remove_healthcheck", "", map[string]any{"service": "db"}), `{"service_changes":{"db":{"healthcheck":{}}}}`; got != want {
		t.Fatalf("patch %s\nwant  %s", got, want)
	}
	if got, want := orderingPatch(t, "berth_compose_set_init", "", map[string]any{"service": "db"}), `{"service_changes":{"db":{"init":true}}}`; got != want {
		t.Fatalf("patch %s\nwant  %s", got, want)
	}
	if got, want := orderingPatch(t, "berth_compose_set_init", "", map[string]any{"service": "db", "enabled": false}), `{"service_changes":{"db":{"init":false}}}`; got != want {
		t.Fatalf("patch %s\nwant  %s", got, want)
	}
}

func TestComposeDependenciesKeepOthersAndReadTheShortForm(t *testing.T) {
	got := orderingPatch(t, "berth_compose_add_dependency", `{"image":"app","depends_on":["cache"]}`, map[string]any{"service": "db", "depends-on": "queue", "condition": "service_healthy"})
	want := `{"service_changes":{"db":{"depends_on":{"cache":{"condition":"service_started"},"queue":{"condition":"service_healthy"}}}}}`
	if got != want {
		t.Fatalf("patch %s\nwant  %s", got, want)
	}
	got = orderingPatch(t, "berth_compose_remove_dependency", `{"image":"app","depends_on":{"cache":{"condition":"service_healthy","required":false}}}`, map[string]any{"service": "db", "depends-on": "cache"})
	if want := `{"service_changes":{"db":{"depends_on":{}}}}`; got != want {
		t.Fatalf("patch %s\nwant  %s", got, want)
	}
}

func TestComposeOrderingRefusals(t *testing.T) {
	for name, input := range map[string]struct {
		tool  string
		input map[string]any
	}{
		"no test":           {"berth_compose_set_healthcheck", map[string]any{"service": "db"}},
		"test and disable":  {"berth_compose_set_healthcheck", map[string]any{"service": "db", "test": []any{"true"}, "disable": true}},
		"bad condition":     {"berth_compose_add_dependency", map[string]any{"service": "db", "depends-on": "x", "condition": "started"}},
		"itself":            {"berth_compose_add_dependency", map[string]any{"service": "db", "depends-on": "db"}},
		"absent dependency": {"berth_compose_remove_dependency", map[string]any{"service": "db", "depends-on": "x"}},
	} {
		api := &secretsAPI{}
		input.input["yes"] = true
		if _, err := runMCPToolAgainst(t, input.tool, api.handler(t), secretsInput(input.input)); err == nil || len(api.patches) != 0 {
			t.Fatalf("%s: err=%v patches=%v", name, err, api.patches)
		}
	}
}
