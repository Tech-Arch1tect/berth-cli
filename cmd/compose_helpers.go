package cmd

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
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

func serviceChanges(serviceName string, changes berth.ServiceChanges) *berth.ComposeChanges {
	compose := berth.NewComposeChanges()
	compose.SetServiceChanges(map[string]berth.ServiceChanges{serviceName: changes})
	return compose
}

func updateComposeWithConfirm(c *client.Client, serverID int32, stackName string, changes *berth.ComposeChanges, skipConfirm bool) error {
	result, err := patchCompose(c, serverID, stackName, changes, true)
	if err != nil {
		return fmt.Errorf("failed to preview changes: %w", err)
	}
	if result.HasOriginalYaml() && result.HasModifiedYaml() {
		displayDiff(result.GetOriginalYaml(), result.GetModifiedYaml())
	}
	if !skipConfirm && !confirmApply() {
		fmt.Println("Cancelled.")
		os.Exit(0)
	}
	if _, err := patchCompose(c, serverID, stackName, changes, false); err != nil {
		return fmt.Errorf("failed to apply changes: %w", err)
	}
	return nil
}

func patchCompose(c *client.Client, serverID int32, stackName string, changes *berth.ComposeChanges, preview bool) (*berth.UpdateComposeResponse, error) {
	request := berth.NewUpdateComposeRequest(*changes)
	request.SetPreview(preview)
	resp, _, err := c.API.ComposeAPI.ApiV1ServersServeridStacksStacknameComposePatch(c.Ctx, serverID, stackName).UpdateComposeRequest(*request).Execute()
	var apiErr *berth.GenericOpenAPIError
	if errors.As(err, &apiErr) {
		var body struct {
			Error struct {
				Message string `json:"message"`
			} `json:"error"`
		}
		if json.Unmarshal(apiErr.Body(), &body) == nil && body.Error.Message != "" {
			return nil, fmt.Errorf("API error: %s", body.Error.Message)
		}
	}
	if err != nil {
		return nil, err
	}
	if !resp.Success {
		if reason := resp.Error.Get(); reason != nil && reason.Message != "" {
			return nil, fmt.Errorf("API error: %s", reason.Message)
		}
		return nil, fmt.Errorf("API returned success=false")
	}
	return &resp.Data, nil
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
