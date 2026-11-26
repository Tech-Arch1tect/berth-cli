package cmd

import (
	"fmt"
	"strings"

	"github.com/spf13/cobra"
	berth "github.com/tech-arch1tect/berth-go-api-client"
)

var composeAddVolumeCmd = &cobra.Command{
	Use:   "add-volume <service> <volume-mount>",
	Short: "Add a volume mount to a service",
	Long: `Add a volume mount to a service in a Docker Compose stack.

Volume format: source:target[:ro]
  - Bind mount: ./path:/container/path or /host/path:/container/path
  - Named volume: volume-name:/container/path
  - Read-only: append :ro

Examples:
  # Add bind mount
  berth-cli compose add-volume -s 1 -n my-stack nginx ./html:/usr/share/nginx/html

  # Add named volume
  berth-cli compose add-volume -s 1 -n my-stack db data:/var/lib/mysql

  # Add read-only mount
  berth-cli compose add-volume -s 1 -n my-stack app ./config:/app/config:ro

  # Skip confirmation
  berth-cli compose add-volume -s 1 -n my-stack nginx ./logs:/var/log/nginx --yes`,
	Args:        cobra.ExactArgs(2),
	RunE:        runComposeAddVolume,
	Annotations: mcpMetadata("confirm-write", "service", "volume-mount"),
}

var composeRemoveVolumeCmd = &cobra.Command{
	Use:   "remove-volume <service> <target-path>",
	Short: "Remove a volume mount from a service",
	Long: `Remove a volume mount from a service by its container target path.

Examples:
  # Remove volume by target path
  berth-cli compose remove-volume -s 1 -n my-stack nginx /usr/share/nginx/html

  # Skip confirmation
  berth-cli compose remove-volume -s 1 -n my-stack nginx /var/log/nginx --yes`,
	Args:        cobra.ExactArgs(2),
	RunE:        runComposeRemoveVolume,
	Annotations: mcpMetadata("confirm-write", "service", "target-path"),
}

func init() {
	composeCmd.AddCommand(composeAddVolumeCmd)
	composeCmd.AddCommand(composeRemoveVolumeCmd)
	addYesFlag(composeAddVolumeCmd)
	addYesFlag(composeRemoveVolumeCmd)
}

func parseVolumeMount(s string) (berth.VolumeMount2, error) {
	var volume berth.VolumeMount2
	parts := strings.Split(s, ":")
	switch len(parts) {
	case 2:
		volume.Source, volume.Target = parts[0], parts[1]
	case 3:
		volume.Source, volume.Target = parts[0], parts[1]
		if parts[2] != "ro" {
			return volume, fmt.Errorf("invalid volume option: %s (expected 'ro')", parts[2])
		}
		volume.SetReadOnly(true)
	default:
		return volume, fmt.Errorf("invalid volume format: %s (expected source:target[:ro])", s)
	}
	volume.Type = "volume"
	if strings.HasPrefix(volume.Source, "./") || strings.HasPrefix(volume.Source, "/") || strings.HasPrefix(volume.Source, "../") {
		volume.Type = "bind"
	}
	return volume, nil
}

func normalizeVolumeEntry(v any) (berth.VolumeMount2, error) {
	switch val := v.(type) {
	case map[string]any:
		volume := berth.VolumeMount2{Type: composeString(val["type"]), Source: composeString(val["source"]), Target: composeString(val["target"])}
		if readOnly, ok := val["read_only"].(bool); ok && readOnly {
			volume.SetReadOnly(true)
		}
		return volume, nil
	case string:
		return parseVolumeMount(val)
	default:
		return berth.VolumeMount2{}, fmt.Errorf("unsupported volume format: %T", v)
	}
}

func getCurrentVolumes(services map[string]map[string]any, serviceName string) ([]berth.VolumeMount2, error) {
	service, ok := services[serviceName]
	if !ok {
		return nil, fmt.Errorf("service '%s' not found", serviceName)
	}
	volumes := []berth.VolumeMount2{}
	volumesRaw, ok := service["volumes"]
	if !ok || volumesRaw == nil {
		return volumes, nil
	}
	volumesSlice, ok := volumesRaw.([]any)
	if !ok {
		return nil, fmt.Errorf("invalid volumes format")
	}
	for _, v := range volumesSlice {
		volume, err := normalizeVolumeEntry(v)
		if err != nil {
			return nil, fmt.Errorf("invalid volume entry: %v", err)
		}
		volumes = append(volumes, volume)
	}
	return volumes, nil
}

func runComposeAddVolume(cmd *cobra.Command, args []string) error {
	c, err := newClient(cmd)
	if err != nil {
		return err
	}

	serverID, err := getServerID(cmd)
	if err != nil {
		return err
	}

	stackName := getStackName(cmd)
	serviceName := args[0]
	volumeStr := args[1]
	skipConfirm, _ := cmd.Flags().GetBool("yes")

	newVolume, err := parseVolumeMount(volumeStr)
	if err != nil {
		return err
	}

	resp, _, err := c.API.ComposeAPI.ApiV1ServersServeridStacksStacknameComposeGet(c.Ctx, serverID, stackName).Execute()
	if err != nil {
		return fmt.Errorf("failed to get compose config: %w", err)
	}

	data := resp.GetData()

	currentVolumes, err := getCurrentVolumes(data.GetServices(), serviceName)
	if err != nil {
		return err
	}

	for _, v := range currentVolumes {
		if v.Target == newVolume.Target {
			return fmt.Errorf("volume mount to '%s' already exists", newVolume.Target)
		}
	}

	changes := berth.NewServiceChanges()
	changes.SetVolumes(append(currentVolumes, newVolume))
	if err := updateComposeWithConfirm(c, serverID, stackName, serviceChanges(serviceName, *changes), skipConfirm); err != nil {
		return err
	}

	fmt.Printf("Successfully added volume mount to '%s' for service '%s'\n", newVolume.Target, serviceName)
	return nil
}

func runComposeRemoveVolume(cmd *cobra.Command, args []string) error {
	c, err := newClient(cmd)
	if err != nil {
		return err
	}

	serverID, err := getServerID(cmd)
	if err != nil {
		return err
	}

	stackName := getStackName(cmd)
	serviceName := args[0]
	targetPath := args[1]
	skipConfirm, _ := cmd.Flags().GetBool("yes")

	resp, _, err := c.API.ComposeAPI.ApiV1ServersServeridStacksStacknameComposeGet(c.Ctx, serverID, stackName).Execute()
	if err != nil {
		return fmt.Errorf("failed to get compose config: %w", err)
	}

	data := resp.GetData()

	currentVolumes, err := getCurrentVolumes(data.GetServices(), serviceName)
	if err != nil {
		return err
	}

	newVolumes := []berth.VolumeMount2{}
	found := false
	for _, v := range currentVolumes {
		if v.Target == targetPath {
			found = true
			continue
		}
		newVolumes = append(newVolumes, v)
	}

	if !found {
		return fmt.Errorf("volume mount to '%s' not found", targetPath)
	}

	changes := berth.NewServiceChanges()
	changes.SetVolumes(newVolumes)
	if err := updateComposeWithConfirm(c, serverID, stackName, serviceChanges(serviceName, *changes), skipConfirm); err != nil {
		return err
	}

	fmt.Printf("Successfully removed volume mount to '%s' from service '%s'\n", targetPath, serviceName)
	return nil
}
