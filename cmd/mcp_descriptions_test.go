package cmd

import (
	"regexp"
	"strings"
	"testing"
)

var mcpCLISyntax = regexp.MustCompile(`berth-cli |(^|[\s(\x60'"])--?[a-z]|(^|\s)--(\s|$)`)

func TestMCPToolDescriptionsAreWrittenForTools(t *testing.T) {
	commands, err := collectMCPCommands(rootCmd)
	if err != nil {
		t.Fatal(err)
	}
	for _, command := range commands {
		tool := command.tool
		if match := mcpCLISyntax.FindString(tool.Description); match != "" {
			t.Errorf("%s description uses CLI syntax %q:\n%s", tool.Name, match, tool.Description)
		}
		properties := tool.InputSchema.(map[string]any)["properties"].(map[string]any)
		for name, value := range properties {
			description, _ := value.(map[string]any)["description"].(string)
			if strings.TrimSpace(description) == "" || strings.EqualFold(description, strings.ReplaceAll(name, "-", " ")) {
				t.Errorf("%s argument %s has no real description: %q", tool.Name, name, description)
			}
			if match := mcpCLISyntax.FindString(description); match != "" {
				t.Errorf("%s argument %s description uses CLI syntax %q: %q", tool.Name, name, match, description)
			}
			if strings.Contains(description, "(required)") {
				t.Errorf("%s argument %s repeats the schema's required marker: %q", tool.Name, name, description)
			}
			if name == "no-colour" || (name == "output" && tool.Name != "berth_logs") {
				t.Errorf("%s exposes the %s argument", tool.Name, name)
			}
		}
	}
}

func TestMCPRequiredFlagsStayRequired(t *testing.T) {
	commands, err := collectMCPCommands(rootCmd)
	if err != nil {
		t.Fatal(err)
	}
	for _, command := range commands {
		if command.tool.Name != "berth_backups_files" {
			continue
		}
		required := strings.Join(command.tool.InputSchema.(map[string]any)["required"].([]string), ",")
		for _, name := range []string{"server-id", "stack", "component"} {
			if !strings.Contains(","+required+",", ","+name+",") {
				t.Errorf("%s is not required: %s", name, required)
			}
		}
		return
	}
	t.Fatal("berth_backups_files is missing")
}

func TestMCPToolsExplainPreviewsAndWhereStacksComeFrom(t *testing.T) {
	commands, err := collectMCPCommands(rootCmd)
	if err != nil {
		t.Fatal(err)
	}
	for _, command := range commands {
		description := command.tool.Description
		properties := command.tool.InputSchema.(map[string]any)["properties"].(map[string]any)
		_, hasStack := properties["stack"]
		if hasStack && !strings.Contains(description, "berth_list_stacks") {
			t.Errorf("%s does not say where stack names come from", command.tool.Name)
		}
		if command.preview && !strings.Contains(description, "yes=true") {
			t.Errorf("%s does not explain its preview", command.tool.Name)
		}
	}
}

func TestMCPHiddenOutputFlagsStillProduceJSON(t *testing.T) {
	commands, err := collectMCPCommands(rootCmd)
	if err != nil {
		t.Fatal(err)
	}
	for _, command := range commands {
		if command.tool.Name != "berth_list_servers" {
			continue
		}
		argv, err := command.arguments(map[string]any{})
		if err != nil {
			t.Fatal(err)
		}
		joined := strings.Join(argv, " ")
		if !strings.Contains(joined, "--output=json") || !strings.Contains(joined, "--no-colour=true") {
			t.Fatalf("hidden output flags not fixed: %v", argv)
		}
		return
	}
	t.Fatal("berth_list_servers missing")
}
