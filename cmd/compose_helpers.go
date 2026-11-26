package cmd

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"sort"
	"strings"

	"github.com/Tech-Arch1tect/berth-cli/pkg/client"
	berth "github.com/tech-arch1tect/berth-go-api-client"
)

func serviceNotFoundError(services map[string]map[string]any, serviceName string) error {
	names := make([]string, 0, len(services))
	for name := range services {
		names = append(names, name)
	}
	sort.Strings(names)
	return fmt.Errorf("service '%s' not found in stack; available services: %s", serviceName, strings.Join(names, ", "))
}

func updateComposeWithConfirm(c *client.Client, serverID int32, stackName string, changes *berth.ComposeChanges, skipConfirm bool) error {
	req := berth.NewUpdateComposeRequest(*changes)
	req.SetPreview(true)

	result, _, err := c.API.ComposeAPI.ApiV1ServersServeridStacksStacknameComposePatch(c.Ctx, serverID, stackName).
		UpdateComposeRequest(*req).Execute()
	if err != nil {
		return fmt.Errorf("failed to preview changes: %w", err)
	}

	data := result.GetData()
	if data.HasOriginalYaml() && data.HasModifiedYaml() {
		displayDiff(data.GetOriginalYaml(), data.GetModifiedYaml())
	}

	if !skipConfirm {
		if !confirmApply() {
			fmt.Println("Cancelled.")
			os.Exit(0)
		}
	}

	req.SetPreview(false)
	_, _, err = c.API.ComposeAPI.ApiV1ServersServeridStacksStacknameComposePatch(c.Ctx, serverID, stackName).
		UpdateComposeRequest(*req).Execute()
	if err != nil {
		return fmt.Errorf("failed to apply changes: %w", err)
	}

	return nil
}

const diffCellLimit = 4 << 20

func displayDiff(original, modified string) {
	fmt.Println()
	changes := lineDiff(original, modified)
	for _, line := range changes {
		fmt.Println(line)
	}
	if len(changes) == 0 {
		fmt.Println("No changes detected.")
	}
	fmt.Println()
}

func diffLines(text string) []string {
	text = strings.TrimSpace(text)
	if text == "" {
		return nil
	}
	return strings.Split(text, "\n")
}

func lineDiff(original, modified string) []string {
	before, after := diffLines(original), diffLines(modified)
	for len(before) > 0 && len(after) > 0 && before[0] == after[0] {
		before, after = before[1:], after[1:]
	}
	for len(before) > 0 && len(after) > 0 && before[len(before)-1] == after[len(after)-1] {
		before, after = before[:len(before)-1], after[:len(after)-1]
	}
	var changes []string
	if len(before)*len(after) > diffCellLimit {
		for _, line := range before {
			changes = append(changes, "- "+line)
		}
		for _, line := range after {
			changes = append(changes, "+ "+line)
		}
		return changes
	}
	width := len(after) + 1
	common := make([]int, (len(before)+1)*width)
	for i := len(before) - 1; i >= 0; i-- {
		for j := len(after) - 1; j >= 0; j-- {
			if before[i] == after[j] {
				common[i*width+j] = common[(i+1)*width+j+1] + 1
			} else {
				common[i*width+j] = max(common[(i+1)*width+j], common[i*width+j+1])
			}
		}
	}
	i, j := 0, 0
	for i < len(before) || j < len(after) {
		switch {
		case i < len(before) && j < len(after) && before[i] == after[j]:
			i, j = i+1, j+1
		case j == len(after) || (i < len(before) && common[(i+1)*width+j] >= common[i*width+j+1]):
			changes = append(changes, "- "+before[i])
			i++
		default:
			changes = append(changes, "+ "+after[j])
			j++
		}
	}
	return changes
}

func confirmApply() bool {
	fmt.Print("Apply these changes? [y/N]: ")
	reader := bufio.NewReader(os.Stdin)
	response, _ := reader.ReadString('\n')
	response = strings.TrimSpace(response)
	return response == "y" || response == "Y"
}

func updateComposeRaw(c *client.Client, serverID int32, stackName string, changes map[string]any, skipConfirm bool) error {

	serverURL := c.API.GetConfig().Servers[0].URL

	result, err := doComposeRawRequest(c, serverURL, serverID, stackName, changes, true)
	if err != nil {
		return fmt.Errorf("failed to preview changes: %w", err)
	}

	if result.OriginalYAML != "" && result.ModifiedYAML != "" {
		displayDiff(result.OriginalYAML, result.ModifiedYAML)
	}

	if !skipConfirm {
		if !confirmApply() {
			fmt.Println("Cancelled.")
			os.Exit(0)
		}
	}

	_, err = doComposeRawRequest(c, serverURL, serverID, stackName, changes, false)
	if err != nil {
		return fmt.Errorf("failed to apply changes: %w", err)
	}

	return nil
}

type rawUpdateResult struct {
	Success      bool   `json:"success"`
	Message      string `json:"message,omitempty"`
	OriginalYAML string `json:"original_yaml,omitempty"`
	ModifiedYAML string `json:"modified_yaml,omitempty"`
}

func doComposeRawRequest(c *client.Client, serverURL string, serverID int32, stackName string, changes map[string]any, preview bool) (*rawUpdateResult, error) {
	payload := map[string]any{
		"changes": changes,
		"preview": preview,
	}

	jsonData, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("failed to marshal payload: %w", err)
	}

	url := fmt.Sprintf("%s/api/v1/servers/%d/stacks/%s/compose", serverURL, serverID, stackName)

	req, err := http.NewRequestWithContext(c.Ctx, "PATCH", url, bytes.NewBuffer(jsonData))
	if err != nil {
		return nil, fmt.Errorf("failed to create request: %w", err)
	}

	if token := c.Ctx.Value(berth.ContextAccessToken); token != nil {
		req.Header.Set("Authorization", "Bearer "+token.(string))
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := c.API.GetConfig().HTTPClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("failed to send request: %w", err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("failed to read response: %w", err)
	}

	if resp.StatusCode != http.StatusOK {
		var errResp map[string]any
		if json.Unmarshal(body, &errResp) == nil {
			if msg, ok := errResp["error"].(string); ok {
				return nil, fmt.Errorf("API error: %s", msg)
			}
		}
		return nil, fmt.Errorf("request failed: %s - %s", resp.Status, string(body))
	}

	var result rawUpdateResult
	if err := json.Unmarshal(body, &result); err != nil {
		return nil, fmt.Errorf("failed to decode response: %w", err)
	}

	return &result, nil
}
