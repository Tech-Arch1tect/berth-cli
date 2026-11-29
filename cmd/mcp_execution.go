package cmd

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/Tech-Arch1tect/berth-cli/pkg/config"
)

const mcpOutputLimit = 1 << 20

var mcpRedacted = []byte("[redacted]")

type mcpOutput struct {
	Text      string `json:"text"`
	Encoding  string `json:"encoding"`
	Truncated bool   `json:"truncated"`
}

type mcpExecutionResult struct {
	Stdout      mcpOutput `json:"stdout"`
	Data        any       `json:"data,omitempty"`
	Stderr      mcpOutput `json:"stderr"`
	ExitCode    *int      `json:"exit_code"`
	PreviewOnly bool      `json:"preview_only"`
	Cancelled   bool      `json:"cancelled"`
}

type mcpExecutor struct {
	executable  string
	environment []string
	key         []byte
	server      string
	uploadDir   string
	downloadDir string
	stateKey    []byte
}

func newMCPExecutor(cfg *config.Config) (*mcpExecutor, error) {
	executable, err := os.Executable()
	if err != nil {
		return nil, fmt.Errorf("locating the CLI executable: %w", err)
	}
	environment := os.Environ()
	frozen := make([]string, 0, len(environment)+5)
	for _, entry := range environment {
		name, _, _ := strings.Cut(entry, "=")
		switch name {
		case "BERTH_MCP_CHILD", "BERTH_SERVER_URL", "BERTH_API_KEY", "BERTH_INSECURE", "NO_COLOR":
			continue
		}
		frozen = append(frozen, entry)
	}
	frozen = append(frozen,
		"BERTH_MCP_CHILD=1",
		"BERTH_SERVER_URL="+cfg.Server,
		"BERTH_API_KEY="+cfg.APIKey,
		"BERTH_INSECURE="+strconv.FormatBool(cfg.Insecure),
		"NO_COLOR=1",
	)
	stateKey := make([]byte, 32)
	if _, err := rand.Read(stateKey); err != nil {
		return nil, fmt.Errorf("creating the request state key: %w", err)
	}
	return &mcpExecutor{executable: executable, environment: frozen, key: []byte(cfg.APIKey), server: cfg.Server, stateKey: stateKey}, nil
}

func (e *mcpExecutor) execute(ctx context.Context, command mcpCommand, input map[string]any) (mcpExecutionResult, error) {
	var stdin io.Reader
	if command.download {
		return mcpExecutionResult{}, fmt.Errorf("downloads must be approved before they run")
	}
	if content, ok := input[command.stdinFlag].(string); ok && command.stdinFlag != "" {
		stdin = strings.NewReader(content)
	}
	return e.run(ctx, command, input, stdin)
}

func (e *mcpExecutor) run(ctx context.Context, command mcpCommand, input map[string]any, stdin io.Reader) (mcpExecutionResult, error) {
	result := mcpExecutionResult{
		Stdout:      mcpOutput{Encoding: "utf-8"},
		Stderr:      mcpOutput{Encoding: "utf-8"},
		PreviewOnly: command.preview && input["yes"] != true,
	}
	if command.upload && stdin == nil {
		return result, fmt.Errorf("local uploads must be approved before they run")
	}
	arguments, err := command.arguments(input)
	if err != nil {
		result.Cancelled = ctx.Err() != nil
		return result, fmt.Errorf("invalid CLI arguments: %s", e.redact(err.Error()))
	}
	stdout := mcpCapture{key: e.key}
	stderr := mcpCapture{key: e.key}
	child := exec.CommandContext(ctx, e.executable, arguments...)
	child.Env = e.environment
	child.Stdin = stdin
	child.Stdout = &stdout
	child.Stderr = &stderr
	err = child.Run()
	result.Stdout = stdout.output()
	if data, ok := mcpJSON(result.Stdout); ok {
		result.Data = data
		result.Stdout.Text = ""
	}
	result.Stderr = stderr.output()
	result.Cancelled = ctx.Err() != nil
	if child.ProcessState != nil && child.ProcessState.Exited() {
		code := child.ProcessState.ExitCode()
		result.ExitCode = &code
	}
	if result.Cancelled {
		return result, fmt.Errorf("local CLI execution cancelled; remote operations may continue")
	}
	if err != nil {
		return result, fmt.Errorf("local CLI execution failed: %s", e.redact(err.Error()))
	}
	return result, nil
}

func (e *mcpExecutor) redact(text string) string {
	if len(e.key) == 0 {
		return text
	}
	return strings.ReplaceAll(text, string(e.key), string(mcpRedacted))
}

func mcpJSON(output mcpOutput) (any, bool) {
	if output.Truncated || output.Encoding != "utf-8" {
		return nil, false
	}
	decoder := json.NewDecoder(strings.NewReader(output.Text))
	decoder.UseNumber()
	var data any
	if decoder.Decode(&data) != nil || data == nil {
		return nil, false
	}
	if !errors.Is(decoder.Decode(new(any)), io.EOF) {
		return nil, false
	}
	return data, true
}

type mcpCapture struct {
	data      []byte
	key       []byte
	truncated bool
}

func (c *mcpCapture) Write(data []byte) (int, error) {
	length := len(data)
	if length > mcpOutputLimit-len(c.data) {
		c.truncated = true
	}
	limit := mcpOutputLimit + max(0, len(c.key)-1)
	data = data[:min(length, limit-len(c.data))]
	if len(data) == 0 {
		return length, nil
	}
	needed := len(c.data) + len(data)
	if needed > cap(c.data) {
		capacity := min(max(needed, 2*cap(c.data)), limit)
		grown := make([]byte, len(c.data), capacity)
		copy(grown, c.data)
		c.data = grown
	}
	c.data = append(c.data, data...)
	return length, nil
}

func (c *mcpCapture) output() mcpOutput {
	data := c.data
	if len(c.key) > 0 && bytes.Contains(data, c.key) {
		data = bytes.ReplaceAll(data, c.key, mcpRedacted)
	}
	if len(data) > mcpOutputLimit {
		data = data[:mcpOutputLimit]
		c.truncated = true
	}
	result := mcpOutput{Encoding: "utf-8", Truncated: c.truncated}
	if utf8.Valid(data) {
		result.Text = string(data)
	} else {
		result.Text = base64.StdEncoding.EncodeToString(data)
		result.Encoding = "base64"
	}
	return result
}
