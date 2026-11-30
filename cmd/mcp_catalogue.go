package cmd

import (
	"bytes"
	"encoding/csv"
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
)

type mcpPositional struct {
	name     string
	required bool
	array    bool
}
type mcpFlagGroup struct {
	names    []string
	required bool
}

type mcpCommand struct {
	tool           *mcp.Tool
	preview        bool
	positionals    []mcpPositional
	flags          []*pflag.Flag
	required       []string
	path           []string
	exec           bool
	upload         bool
	download       bool
	stdinFlag      string
	fixedArguments []string
	groups         []mcpFlagGroup
}

const mcpStdinAnnotation = "mcp_stdin"

var mcpPropertyName = regexp.MustCompile(`^[a-z][a-z0-9-]*$`)

func mcpMetadata(risk string, positionals ...string) map[string]string {
	annotations := map[string]string{"mcp-risk": risk}
	specs := make([]string, len(positionals))
	for index, positional := range positionals {
		spec, description, _ := strings.Cut(positional, "|")
		specs[index] = spec
		if description != "" {
			annotations["mcp-positional:"+strings.TrimRight(spec, ".?")] = description
		}
	}
	annotations["mcp-positionals"] = strings.Join(specs, ",")
	return annotations
}

const mcpVisibleAnnotation = "mcp_visible"

var mcpPositionalDescriptions = map[string]string{
	"service":      "Service name as defined in the stack's compose file (see berth_compose_get or berth_inspect)",
	"service-name": "Service name as defined in the stack's compose file",
	"old-name":     "Current service name",
	"new-name":     "New service name; must not already exist in the stack",
	"image":        "Image reference, for example nginx:1.27 or ghcr.io/org/app:2.1",
	"command":      "Program and its arguments as separate strings, for example [\"npm\", \"run\", \"start\"]",
	"entrypoint":   "Entrypoint program and its arguments as separate strings, for example [\"/docker-entrypoint.sh\"]",
	"key-value":    "Pair written as KEY=value",
	"key":          "Name to remove",
	"network-name": "Name of a network defined at stack level",
	"port-mapping": "Port as [host_ip:]published:target[/protocol], for example 8080:80 or 127.0.0.1:8443:443/tcp",
	"policy":       "Restart policy: no, always, on-failure or unless-stopped",
	"config-name":  "Name of the stack-level config",
	"secret-name":  "Name of the stack-level secret",
	"volume-name":  "Name of the stack-level volume",
	"volume-mount": "Mount as source:target[:ro]; a source starting with ./, ../ or / is a bind mount, otherwise a named volume",
	"target-path":  "Container path of the mount to remove, for example /var/lib/data",
	"path":         "Path relative to the stack directory",
	"local-path":   "Path of a file on the computer running the MCP server",
	"operation-id": "Operation ID from berth_operations_list or from a Docker operation result",
}

func mcpTransportMetadata() map[string]string {
	return map[string]string{"mcp-risk": "transport"}
}

func init() {
	existing := make(map[*cobra.Command]bool)
	for _, command := range rootCmd.Commands() {
		existing[command] = true
	}
	rootCmd.InitDefaultHelpCmd()
	rootCmd.InitDefaultCompletionCmd()
	var mark func(*cobra.Command)
	mark = func(command *cobra.Command) {
		command.Annotations = mcpTransportMetadata()
		for _, child := range command.Commands() {
			mark(child)
		}
	}
	for _, command := range rootCmd.Commands() {
		if !existing[command] {
			mark(command)
		}
	}
}

func collectMCPCommands(root *cobra.Command) ([]mcpCommand, error) {
	var commands []mcpCommand
	names := make(map[string]bool)
	var visit func(*cobra.Command, []string) error
	visit = func(command *cobra.Command, path []string) error {
		if command.Runnable() && command.Annotations["mcp-risk"] != "transport" {
			entry, err := describeMCPCommand(command, path)
			if err != nil {
				return fmt.Errorf("MCP command %s: %w", command.CommandPath(), err)
			}
			if names[entry.tool.Name] {
				return fmt.Errorf("MCP tool name collision: %s", entry.tool.Name)
			}
			names[entry.tool.Name] = true
			commands = append(commands, entry)
		}
		for _, child := range command.Commands() {
			childPath := make([]string, len(path)+1)
			copy(childPath, path)
			childPath[len(path)] = child.Name()
			if err := visit(child, childPath); err != nil {
				return err
			}
		}
		return nil
	}
	if err := visit(root, nil); err != nil {
		return nil, err
	}
	return commands, nil
}

func describeMCPCommand(command *cobra.Command, path []string) (mcpCommand, error) {
	entry := mcpCommand{path: path, required: []string{}}
	risk := command.Annotations["mcp-risk"]
	switch risk {
	case "read", "write":
	case "confirm-write":
		entry.preview = true
	case "exec":
		entry.exec = true
	case "local-upload":
		entry.upload = true
	case "local-download":
		entry.download = true
	default:
		return entry, fmt.Errorf("missing or invalid risk metadata")
	}
	positionalText, ok := command.Annotations["mcp-positionals"]
	if !ok {
		return entry, fmt.Errorf("missing positional metadata")
	}
	properties := make(map[string]any)
	optional := false
	if positionalText != "" {
		parts := strings.Split(positionalText, ",")
		for index, text := range parts {
			positional := mcpPositional{required: !strings.HasSuffix(text, "?")}
			text = strings.TrimSuffix(text, "?")
			positional.array = strings.HasSuffix(text, "...")
			positional.name = strings.TrimSuffix(text, "...")
			if !mcpPropertyName.MatchString(positional.name) || (positional.array && index != len(parts)-1) || (optional && positional.required) {
				return entry, fmt.Errorf("invalid positional metadata %q", positionalText)
			}
			if _, exists := properties[positional.name]; exists {
				return entry, fmt.Errorf("duplicate positional property %q", positional.name)
			}
			optional = optional || !positional.required
			description := command.Annotations["mcp-positional:"+positional.name]
			if description == "" {
				description = mcpPositionalDescriptions[positional.name]
			}
			if description == "" {
				return entry, fmt.Errorf("positional %q has no description", positional.name)
			}
			property := map[string]any{"type": "string", "description": description}
			if positional.array {
				property["type"] = "array"
				property["items"] = map[string]any{"type": "string"}
				if positional.required {
					property["minItems"] = 1
				}
			}
			properties[positional.name] = property
			entry.positionals = append(entry.positionals, positional)
			if positional.required {
				entry.required = append(entry.required, positional.name)
			}
		}
	}
	usagePositionals := 0
	usage := strings.Fields(command.Use)
	if len(usage) == 0 {
		return entry, fmt.Errorf("missing command usage")
	}
	for _, token := range usage[1:] {
		if token != "--" {
			usagePositionals++
		}
	}
	metadataPositionals := len(entry.positionals)
	if entry.exec {
		metadataPositionals++
	}
	if usagePositionals != metadataPositionals {
		return entry, fmt.Errorf("positional metadata does not cover command usage")
	}
	if entry.exec {
		if len(entry.positionals) != 2 || entry.positionals[0].array || !entry.positionals[1].array {
			return entry, fmt.Errorf("exec requires service and command positional metadata")
		}
		properties[entry.positionals[0].name].(map[string]any)["pattern"] = "^[^-]"
		properties[entry.positionals[0].name].(map[string]any)["minLength"] = 1
	}
	flags := pflag.NewFlagSet(command.Name(), pflag.ContinueOnError)
	flags.AddFlagSet(command.LocalFlags())
	flags.AddFlagSet(command.InheritedFlags())
	var flagError error
	flags.VisitAll(func(flag *pflag.Flag) {
		if flagError != nil || mcpExcludedFlag(flag) || (entry.upload && flag.Name == "yes") {
			return
		}
		if (flag.Name == "output" || flag.Name == "no-colour") && len(flag.Annotations[mcpVisibleAnnotation]) == 0 {
			entry.fixedArguments = append(entry.fixedArguments, map[string]string{"output": "--output=json", "no-colour": "--no-colour=true"}[flag.Name])
			return
		}
		if _, exists := properties[flag.Name]; exists {
			flagError = fmt.Errorf("flag and positional property collision: %s", flag.Name)
			return
		}
		property, err := mcpFlagSchema(flag)
		if err != nil {
			flagError = err
			return
		}
		stdin := len(flag.Annotations[mcpStdinAnnotation]) > 0
		if stdin {
			if entry.stdinFlag != "" || flag.Value.Type() != "string" {
				flagError = fmt.Errorf("only one string flag can be sent on standard input")
				return
			}
			entry.stdinFlag = flag.Name
		}
		if stdin || len(flag.Annotations[cobra.BashCompOneRequiredFlag]) > 0 {
			delete(property, "default")
			entry.required = append(entry.required, flag.Name)
		}
		properties[flag.Name] = property
		entry.flags = append(entry.flags, flag)
	})
	if flagError != nil {
		return entry, flagError
	}
	if entry.preview && (flags.Lookup("yes") == nil || flags.Lookup("yes").Value.Type() != "bool") {
		return entry, fmt.Errorf("confirmed write requires a boolean yes flag")
	}
	if entry.upload && (len(entry.positionals) != 2 || entry.positionals[0].name != "local-path" || entry.positionals[0].array || entry.stdinFlag != "" || flags.Lookup("yes") == nil || flags.Lookup("yes").Value.Type() != "bool") {
		return entry, fmt.Errorf("local upload requires local-path and target positionals and a boolean yes flag")
	}
	if entry.download && (len(entry.positionals) != 2 || entry.positionals[1].name != "local-path" || entry.positionals[1].array || entry.stdinFlag != "" || flags.Lookup("overwrite") == nil || flags.Lookup("overwrite").Value.Type() != "bool") {
		return entry, fmt.Errorf("local download requires source and local-path positionals and a boolean overwrite flag")
	}
	if len(path) == 0 || command.Short == "" {
		return entry, fmt.Errorf("missing command path or description")
	}
	destructive := risk != "read"
	schema := map[string]any{"type": "object", "properties": properties, "required": entry.required, "additionalProperties": false}
	entry.groups = mcpFlagGroups(entry.flags)
	var constraints []any
	for _, group := range entry.groups {
		var choices []any
		for index, name := range group.names {
			property, ok := properties[name].(map[string]any)
			if !ok {
				return entry, fmt.Errorf("flag group member %q is unavailable", name)
			}
			delete(property, "default")
			if group.required {
				if property["type"] == "boolean" {
					property["const"] = true
				}
				choices = append(choices, map[string]any{"required": []string{name}})
			} else {
				for _, other := range group.names[index+1:] {
					constraints = append(constraints, map[string]any{"not": map[string]any{"required": []string{name, other}}})
				}
			}
		}
		if group.required {
			constraints = append(constraints, map[string]any{"anyOf": choices})
		}
	}
	if len(constraints) != 0 {
		schema["allOf"] = constraints
	}
	openWorld := true
	entry.tool = &mcp.Tool{
		Name:        "berth_" + strings.ReplaceAll(strings.Join(path, "_"), "-", "_"),
		Description: mcpToolDescription(command, entry, risk, properties),
		InputSchema: schema,
		Annotations: &mcp.ToolAnnotations{Title: command.Short, ReadOnlyHint: risk == "read", DestructiveHint: &destructive, OpenWorldHint: &openWorld},
	}
	return entry, nil
}

func mcpToolDescription(command *cobra.Command, entry mcpCommand, risk string, properties map[string]any) string {
	text := command.Long
	if text == "" {
		text = command.Short
	}
	if index := strings.Index("\n"+text, "\nExamples:"); index >= 0 {
		text = text[:max(index-1, 0)]
	}
	paragraphs := []string{strings.TrimSpace(text)}
	_, hasStack := properties["stack"]
	_, hasServer := properties["server-id"]
	if hasStack && hasServer {
		paragraphs = append(paragraphs, "Find server-id and stack with berth_list_stacks.")
	}
	if entry.preview {
		paragraphs = append(paragraphs, "Changes nothing unless yes is true: without it the result is a preview of the change in stdout. Review the preview, then call again with yes=true to apply it.")
	}
	if _, follows := properties["follow"]; follows && risk == "write" {
		paragraphs = append(paragraphs, "Runs immediately. With follow=true (the default) the call waits for the operation to finish, up to timeout, and returns its output; with follow=false it returns as soon as the operation starts, and the operation can be read later with berth_operations_show.")
	}
	return strings.Join(paragraphs, "\n\n")
}

func mcpFlagGroups(flags []*pflag.Flag) []mcpFlagGroup {
	seen := make(map[string]bool)
	var groups []mcpFlagGroup
	for _, flag := range flags {
		for _, annotation := range []string{"cobra_annotation_one_required", "cobra_annotation_mutually_exclusive"} {
			for _, text := range flag.Annotations[annotation] {
				key := annotation + ":" + text
				if seen[key] {
					continue
				}
				seen[key] = true
				groups = append(groups, mcpFlagGroup{
					names:    strings.Fields(text),
					required: annotation == "cobra_annotation_one_required",
				})
			}
		}
	}
	return groups
}

func mcpExcludedFlag(flag *pflag.Flag) bool {
	switch flag.Name {
	case "server", "api-key", "insecure", "verbose", "ignore-version-mismatch":
		return true
	}
	return len(flag.Annotations[cobra.FlagSetByCobraAnnotation]) > 0
}

func mcpFlagSchema(flag *pflag.Flag) (map[string]any, error) {
	property := map[string]any{"description": strings.TrimSuffix(flag.Usage, " (required)")}
	switch flag.Value.Type() {
	case "string", "duration":
		property["type"] = "string"
		if flag.DefValue != "" {
			property["default"] = flag.DefValue
		}
	case "bool":
		property["type"] = "boolean"
		value, err := strconv.ParseBool(flag.DefValue)
		if err != nil {
			return nil, fmt.Errorf("invalid boolean flag default: %s", flag.Name)
		}
		property["default"] = value
	case "int32":
		property["type"] = "integer"
		property["minimum"] = int64(math.MinInt32)
		property["maximum"] = int64(math.MaxInt32)
		value, err := strconv.ParseInt(flag.DefValue, 10, 32)
		if err != nil {
			return nil, fmt.Errorf("invalid int32 flag default: %s", flag.Name)
		}
		property["default"] = value
	case "stringArray", "stringSlice":
		property["type"] = "array"
		property["items"] = map[string]any{"type": "string"}
	default:
		return nil, fmt.Errorf("unsupported flag type %s for %s", flag.Value.Type(), flag.Name)
	}
	if flag.Name == "output" {
		property["default"] = "json"
	}
	if flag.Name == "no-colour" {
		property["default"] = true
	}
	return property, nil
}

func (c mcpCommand) arguments(input map[string]any) ([]string, error) {
	properties := c.tool.InputSchema.(map[string]any)["properties"].(map[string]any)
	for name := range input {
		if _, known := properties[name]; !known {
			return nil, fmt.Errorf("unknown argument %q", name)
		}
	}
	for _, name := range c.required {
		if _, exists := input[name]; !exists {
			return nil, fmt.Errorf("missing required argument %q", name)
		}
	}
	for _, group := range c.groups {
		provided := 0
		for _, name := range group.names {
			if value, exists := input[name]; exists && (!group.required || value != false) {
				provided++
			}
		}
		if group.required && provided == 0 {
			return nil, fmt.Errorf("one of %s is required", strings.Join(group.names, ", "))
		}
		if !group.required && provided > 1 {
			return nil, fmt.Errorf("%s are mutually exclusive", strings.Join(group.names, ", "))
		}
	}
	argv := append(append([]string(nil), c.path...), c.fixedArguments...)
	for _, flag := range c.flags {
		value, exists := input[flag.Name]
		if flag.Name == c.stdinFlag {
			if _, ok := value.(string); !ok {
				return nil, fmt.Errorf("%s must be a string", flag.Name)
			}
			continue
		}
		if !exists {
			switch flag.Name {
			case "output":
				value = "json"
			case "no-colour":
				value = true
			default:
				continue
			}
		}
		prefix := "--" + flag.Name + "="
		switch flag.Value.Type() {
		case "string", "duration":
			text, ok := value.(string)
			if !ok {
				return nil, fmt.Errorf("%s must be a string", flag.Name)
			}
			if flag.Value.Type() == "duration" {
				if _, err := time.ParseDuration(text); err != nil {
					return nil, fmt.Errorf("invalid %s duration: %w", flag.Name, err)
				}
			}
			argv = append(argv, prefix+text)
		case "bool":
			boolean, ok := value.(bool)
			if !ok {
				return nil, fmt.Errorf("%s must be a boolean", flag.Name)
			}
			argv = append(argv, prefix+strconv.FormatBool(boolean))
		case "int32":
			number, ok := value.(float64)
			if !ok || math.IsNaN(number) || math.IsInf(number, 0) || math.Trunc(number) != number || number < math.MinInt32 || number > math.MaxInt32 {
				return nil, fmt.Errorf("%s must be an integer within the int32 range", flag.Name)
			}
			argv = append(argv, prefix+strconv.FormatFloat(number, 'f', 0, 64))
		case "stringArray", "stringSlice":
			values, err := mcpStrings(value)
			if err != nil {
				return nil, fmt.Errorf("%s: %w", flag.Name, err)
			}
			if flag.Value.Type() == "stringArray" {
				for _, text := range values {
					argv = append(argv, prefix+text)
				}
			} else {
				var buffer bytes.Buffer
				writer := csv.NewWriter(&buffer)
				if err := writer.Write(values); err != nil {
					return nil, err
				}
				writer.Flush()
				if err := writer.Error(); err != nil {
					return nil, err
				}
				encoded := strings.TrimSuffix(buffer.String(), "\n")
				if len(values) == 1 && values[0] == "" {
					encoded = `""`
				}
				argv = append(argv, prefix+encoded)
			}
		}
	}
	var positionals []string
	for _, positional := range c.positionals {
		value, exists := input[positional.name]
		if !exists {
			continue
		}
		if positional.array {
			values, err := mcpStrings(value)
			if err != nil {
				return nil, fmt.Errorf("%s: %w", positional.name, err)
			}
			if positional.required && len(values) == 0 {
				return nil, fmt.Errorf("%s must not be empty", positional.name)
			}
			positionals = append(positionals, values...)
		} else {
			text, ok := value.(string)
			if !ok {
				return nil, fmt.Errorf("%s must be a string", positional.name)
			}
			if c.upload && positional.name == "local-path" {
				text = "-"
			}
			positionals = append(positionals, text)
		}
	}
	if c.exec {
		if len(positionals) < 2 || positionals[0] == "" || strings.HasPrefix(positionals[0], "-") || positionals[1] == "" {
			return nil, fmt.Errorf("exec requires a non-flag service name and a non-empty executable")
		}
		argv = append(argv, positionals[0], "--")
		return append(argv, positionals[1:]...), nil
	}
	if c.upload {
		argv = append(argv, "--yes=true")
	}
	if len(positionals) > 0 {
		argv = append(argv, "--")
		argv = append(argv, positionals...)
	}
	return argv, nil
}

func mcpStrings(value any) ([]string, error) {
	if values, ok := value.([]string); ok {
		return values, nil
	}
	values, ok := value.([]any)
	if !ok {
		return nil, fmt.Errorf("must be an array of strings")
	}
	result := make([]string, len(values))
	for index, value := range values {
		text, ok := value.(string)
		if !ok {
			return nil, fmt.Errorf("element %d must be a string", index)
		}
		result[index] = text
	}
	return result, nil
}
