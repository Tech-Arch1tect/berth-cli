package cmd

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const (
	mcpUploadInputKey   = "upload"
	mcpDownloadInputKey = "download"
)

type mcpApprovalState struct {
	Arguments json.RawMessage `json:"arguments"`
	Path      string          `json:"path"`
	Size      int64           `json:"size"`
	SHA256    string          `json:"sha256"`
	Exists    bool            `json:"exists"`
}

func mcpLocalDir(variable string) (string, error) {
	dir := os.Getenv(variable)
	if dir == "" {
		return "", nil
	}
	resolved, err := filepath.Abs(dir)
	if err == nil {
		resolved, err = filepath.EvalSymlinks(resolved)
	}
	if err != nil {
		return "", fmt.Errorf("%s: %w", variable, err)
	}
	if info, err := os.Stat(resolved); err != nil || !info.IsDir() {
		return "", fmt.Errorf("%s must name an existing directory", variable)
	}
	return resolved, nil
}

func mcpCanElicit(session *mcp.ServerSession) bool {
	if session == nil {
		return false
	}
	params := session.InitializeParams()
	if params == nil || params.Capabilities == nil || params.Capabilities.Elicitation == nil {
		return false
	}
	elicitation := params.Capabilities.Elicitation
	return elicitation.Form != nil || elicitation.URL == nil
}

func mcpRefusal(format string, args ...any) (*mcp.CallToolResult, mcpExecutionResult, error) {
	return nil, mcpExecutionResult{Stdout: mcpOutput{Encoding: "utf-8"}, Stderr: mcpOutput{Encoding: "utf-8"}}, fmt.Errorf(format, args...)
}

func (e *mcpExecutor) approvalRequest(key, title, message string, state mcpApprovalState) (*mcp.CallToolResult, mcpExecutionResult, error) {
	signed, err := e.signApprovalState(state)
	if err != nil {
		return mcpRefusal("cannot record the request: %v", err)
	}
	return &mcp.CallToolResult{
		InputRequests: mcp.InputRequestMap{key: &mcp.ElicitParams{
			Mode:    "form",
			Message: message,
			RequestedSchema: map[string]any{
				"type":       "object",
				"properties": map[string]any{key: map[string]any{"type": "boolean", "title": title, "default": false}},
				"required":   []string{key},
			},
		}},
		RequestState: signed,
	}, mcpExecutionResult{}, nil
}

func (e *mcpExecutor) approvalAnswer(key string, params *mcp.CallToolParamsRaw, current mcpApprovalState) (bool, error) {
	if params == nil || (len(params.InputResponses) == 0 && params.RequestState == "") {
		return false, nil
	}
	approved, err := e.verifyApprovalState(params.RequestState)
	if err != nil {
		return true, fmt.Errorf("the approval could not be verified: %v", err)
	}
	if string(approved.Arguments) != string(current.Arguments) || approved.Path != current.Path || approved.Size != current.Size || approved.SHA256 != current.SHA256 || approved.Exists != current.Exists {
		return true, fmt.Errorf("the file or request changed after it was approved; nothing was transferred")
	}
	response, _ := params.InputResponses[key].(*mcp.ElicitResult)
	if response == nil || response.Action != "accept" || response.Content[key] != true {
		return true, fmt.Errorf("the %s was declined", key)
	}
	return true, nil
}

func (e *mcpExecutor) upload(ctx context.Context, command mcpCommand, input map[string]any, params *mcp.CallToolParamsRaw, canElicit bool) (*mcp.CallToolResult, mcpExecutionResult, error) {
	localPath, _ := input["local-path"].(string)
	if localPath == "" {
		return mcpRefusal("local-path must name a file")
	}
	if info, err := os.Stat(localPath); err != nil || !info.Mode().IsRegular() {
		return mcpRefusal("%s is not a readable regular file", localPath)
	}
	file, err := os.Open(localPath)
	if err != nil {
		return mcpRefusal("cannot open %s: %v", localPath, err)
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return mcpRefusal("%s is not a regular file", localPath)
	}
	opened, err := os.Readlink(fmt.Sprintf("/proc/self/fd/%d", file.Fd()))
	if err != nil {
		opened = ""
	}
	arguments, err := json.Marshal(input)
	if err != nil {
		return mcpRefusal("cannot record the upload request: %v", err)
	}
	digest := sha256.New()
	if _, err := io.Copy(digest, file); err != nil {
		return mcpRefusal("cannot read %s: %v", localPath, err)
	}
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return mcpRefusal("cannot read %s: %v", localPath, err)
	}
	current := mcpApprovalState{Arguments: arguments, Path: opened, Size: info.Size(), SHA256: hex.EncodeToString(digest.Sum(nil))}

	if answered, err := e.approvalAnswer(mcpUploadInputKey, params, current); answered {
		if err != nil {
			return mcpRefusal("%v", err)
		}
		result, err := e.run(ctx, command, input, file)
		return nil, result, err
	}

	if canElicit {
		shown := opened
		if shown == "" {
			shown = localPath
		}
		targetName := command.positionals[1].name
		return e.approvalRequest(mcpUploadInputKey, "Upload this file", fmt.Sprintf(
			"Upload %s (%d bytes) from this computer to %s, server %v, stack %v, as %s %v? Anything already there is replaced.",
			shown, info.Size(), e.server, input["server-id"], input["stack"], targetName, input[targetName],
		), current)
	}

	if e.uploadDir != "" && opened != "" && mcpWithinDir(opened, e.uploadDir) {
		result, err := e.run(ctx, command, input, file)
		return nil, result, err
	}
	return mcpRefusal("uploading a local file needs approval in an MCP client that supports elicitation, or the file must be inside BERTH_MCP_UPLOAD_DIR")
}

func (e *mcpExecutor) download(ctx context.Context, command mcpCommand, input map[string]any, params *mcp.CallToolParamsRaw, canElicit bool) (*mcp.CallToolResult, mcpExecutionResult, error) {
	localPath, _ := input["local-path"].(string)
	if localPath == "" {
		return mcpRefusal("local-path must name a file")
	}
	absolute, err := filepath.Abs(localPath)
	if err != nil {
		return mcpRefusal("cannot resolve %s: %v", localPath, err)
	}
	name := filepath.Base(absolute)
	parent, err := filepath.EvalSymlinks(filepath.Dir(absolute))
	if err != nil || name == string(filepath.Separator) || name == "." || name == ".." {
		return mcpRefusal("%s must name a file in an existing directory", localPath)
	}
	if info, err := os.Stat(parent); err != nil || !info.IsDir() {
		return mcpRefusal("%s must name a file in an existing directory", localPath)
	}
	target := filepath.Join(parent, name)
	existing, statErr := os.Lstat(target)
	exists := statErr == nil
	if exists && (existing.IsDir() || input["overwrite"] != true) {
		return mcpRefusal("%s already exists; set overwrite to replace a file", target)
	}
	resolved := make(map[string]any, len(input))
	for key, value := range input {
		resolved[key] = value
	}
	resolved["local-path"] = target
	arguments, err := json.Marshal(resolved)
	if err != nil {
		return mcpRefusal("cannot record the download request: %v", err)
	}
	current := mcpApprovalState{Arguments: arguments, Path: target, Exists: exists}

	if answered, err := e.approvalAnswer(mcpDownloadInputKey, params, current); answered {
		if err != nil {
			return mcpRefusal("%v", err)
		}
		result, err := e.run(ctx, command, resolved, nil)
		return nil, result, err
	}

	if canElicit {
		replaces := ""
		if exists {
			replaces = " The file already there is replaced."
		}
		return e.approvalRequest(mcpDownloadInputKey, "Save this download", fmt.Sprintf(
			"Save a download from %s, server %v, stack %v, to %s on this computer?%s",
			e.server, input["server-id"], input["stack"], target, replaces,
		), current)
	}

	if e.downloadDir != "" && mcpWithinDir(target, e.downloadDir) {
		result, err := e.run(ctx, command, resolved, nil)
		return nil, result, err
	}
	return mcpRefusal("saving a download on this computer needs approval in an MCP client that supports elicitation, or the local path must be inside BERTH_MCP_DOWNLOAD_DIR")
}

func (e *mcpExecutor) signApprovalState(state mcpApprovalState) (string, error) {
	payload, err := json.Marshal(state)
	if err != nil {
		return "", err
	}
	mac := hmac.New(sha256.New, e.stateKey)
	mac.Write(payload)
	return base64.RawURLEncoding.EncodeToString(payload) + "." + base64.RawURLEncoding.EncodeToString(mac.Sum(nil)), nil
}

func (e *mcpExecutor) verifyApprovalState(token string) (mcpApprovalState, error) {
	var state mcpApprovalState
	encodedPayload, encodedMAC, found := strings.Cut(token, ".")
	payload, payloadErr := base64.RawURLEncoding.DecodeString(encodedPayload)
	signature, signatureErr := base64.RawURLEncoding.DecodeString(encodedMAC)
	if !found || payloadErr != nil || signatureErr != nil {
		return state, fmt.Errorf("malformed request state")
	}
	mac := hmac.New(sha256.New, e.stateKey)
	mac.Write(payload)
	if !hmac.Equal(signature, mac.Sum(nil)) {
		return state, fmt.Errorf("request state was not issued by this server")
	}
	if err := json.Unmarshal(payload, &state); err != nil {
		return state, fmt.Errorf("malformed request state")
	}
	return state, nil
}

func mcpWithinDir(path, dir string) bool {
	relative, err := filepath.Rel(dir, path)
	return err == nil && relative != "." && relative != ".." && !strings.HasPrefix(relative, ".."+string(filepath.Separator)) && !filepath.IsAbs(relative)
}
