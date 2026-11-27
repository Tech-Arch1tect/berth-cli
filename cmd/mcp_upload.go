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

const mcpUploadInputKey = "upload"

type mcpUploadState struct {
	Arguments json.RawMessage `json:"arguments"`
	Path      string          `json:"path"`
	Size      int64           `json:"size"`
	SHA256    string          `json:"sha256"`
}

func mcpUploadDir() (string, error) {
	dir := os.Getenv("BERTH_MCP_UPLOAD_DIR")
	if dir == "" {
		return "", nil
	}
	resolved, err := filepath.Abs(dir)
	if err == nil {
		resolved, err = filepath.EvalSymlinks(resolved)
	}
	if err != nil {
		return "", fmt.Errorf("BERTH_MCP_UPLOAD_DIR: %w", err)
	}
	if info, err := os.Stat(resolved); err != nil || !info.IsDir() {
		return "", fmt.Errorf("BERTH_MCP_UPLOAD_DIR must name an existing directory")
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

func (e *mcpExecutor) upload(ctx context.Context, command mcpCommand, input map[string]any, params *mcp.CallToolParamsRaw, canElicit bool) (*mcp.CallToolResult, mcpExecutionResult, error) {
	refused := mcpExecutionResult{Stdout: mcpOutput{Encoding: "utf-8"}, Stderr: mcpOutput{Encoding: "utf-8"}}
	refuse := func(format string, args ...any) (*mcp.CallToolResult, mcpExecutionResult, error) {
		return nil, refused, fmt.Errorf(format, args...)
	}
	localPath, _ := input["local-path"].(string)
	if localPath == "" {
		return refuse("local-path must name a file")
	}
	if info, err := os.Stat(localPath); err != nil || !info.Mode().IsRegular() {
		return refuse("%s is not a readable regular file", localPath)
	}
	file, err := os.Open(localPath)
	if err != nil {
		return refuse("cannot open %s: %v", localPath, err)
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return refuse("%s is not a regular file", localPath)
	}
	opened, err := os.Readlink(fmt.Sprintf("/proc/self/fd/%d", file.Fd()))
	if err != nil {
		opened = ""
	}
	arguments, err := json.Marshal(input)
	if err != nil {
		return refuse("cannot record the upload request: %v", err)
	}
	digest := sha256.New()
	if _, err := io.Copy(digest, file); err != nil {
		return refuse("cannot read %s: %v", localPath, err)
	}
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return refuse("cannot read %s: %v", localPath, err)
	}
	current := mcpUploadState{Arguments: arguments, Path: opened, Size: info.Size(), SHA256: hex.EncodeToString(digest.Sum(nil))}

	if params != nil && (len(params.InputResponses) > 0 || params.RequestState != "") {
		approved, err := e.verifyUploadState(params.RequestState)
		if err != nil {
			return refuse("the upload approval could not be verified: %v", err)
		}
		if string(approved.Arguments) != string(current.Arguments) || approved.Path != current.Path || approved.Size != current.Size || approved.SHA256 != current.SHA256 {
			return refuse("the file or request changed after it was approved; nothing was uploaded")
		}
		response, _ := params.InputResponses[mcpUploadInputKey].(*mcp.ElicitResult)
		if response == nil || response.Action != "accept" || response.Content[mcpUploadInputKey] != true {
			return refuse("the upload was declined")
		}
		result, err := e.run(ctx, command, input, file)
		return nil, result, err
	}

	if canElicit {
		shown := opened
		if shown == "" {
			shown = localPath
		}
		state, err := e.signUploadState(current)
		if err != nil {
			return refuse("cannot record the upload request: %v", err)
		}
		return &mcp.CallToolResult{
			InputRequests: mcp.InputRequestMap{mcpUploadInputKey: &mcp.ElicitParams{
				Mode: "form",
				Message: fmt.Sprintf(
					"Upload %s (%d bytes) from this computer to %s, server %v, stack %v, as %v? A file already at that path is replaced.",
					shown, info.Size(), e.server, input["server-id"], input["stack"], input["path"],
				),
				RequestedSchema: map[string]any{
					"type": "object",
					"properties": map[string]any{
						mcpUploadInputKey: map[string]any{"type": "boolean", "title": "Upload this file", "default": false},
					},
					"required": []string{mcpUploadInputKey},
				},
			}},
			RequestState: state,
		}, mcpExecutionResult{}, nil
	}

	if e.uploadDir != "" && opened != "" && mcpWithinDir(opened, e.uploadDir) {
		result, err := e.run(ctx, command, input, file)
		return nil, result, err
	}
	return refuse("uploading a local file needs approval in an MCP client that supports elicitation, or the file must be inside BERTH_MCP_UPLOAD_DIR")
}

func (e *mcpExecutor) signUploadState(state mcpUploadState) (string, error) {
	payload, err := json.Marshal(state)
	if err != nil {
		return "", err
	}
	mac := hmac.New(sha256.New, e.stateKey)
	mac.Write(payload)
	return base64.RawURLEncoding.EncodeToString(payload) + "." + base64.RawURLEncoding.EncodeToString(mac.Sum(nil)), nil
}

func (e *mcpExecutor) verifyUploadState(token string) (mcpUploadState, error) {
	var state mcpUploadState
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
