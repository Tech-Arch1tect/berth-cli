package cmd

import (
	"fmt"
	"os"
	"slices"
	"strings"

	"github.com/Tech-Arch1tect/berth-cli/pkg/output"
	"github.com/spf13/cobra"
	berth "github.com/tech-arch1tect/berth-go-api-client"
)

var maintenanceCmd = &cobra.Command{
	Use:         "maintenance",
	Short:       "Inspect and clean up Docker resources on a server",
	Annotations: mcpTransportMetadata(),
}

var maintenanceInfoCmd = &cobra.Command{
	Use:   "info",
	Short: "Show Docker resource usage on a server",
	Long: `Show Docker on a server: version and host details, and for images,
containers, volumes, networks and build cache, how many there are and their
total size. With type, list that type's items instead: ID, name, size, state,
and removal, which says what a prune removes: always (any prune of the type),
with_all (only a prune with all) or never. Needs the docker.maintenance.read
permission.`,
	Args:        cobra.NoArgs,
	RunE:        runMaintenanceInfo,
	Annotations: mcpMetadata("read"),
}

var maintenancePermissionsCmd = &cobra.Command{
	Use:         "permissions",
	Short:       "Show your Docker maintenance permissions on a server",
	Long:        `Show whether the current credentials may read Docker maintenance information on a server and whether they may prune or delete Docker resources there.`,
	Args:        cobra.NoArgs,
	RunE:        runMaintenancePermissions,
	Annotations: mcpMetadata("read"),
}

var maintenancePruneCmd = &cobra.Command{
	Use:   "prune <type>",
	Short: "Remove unused Docker resources of one type",
	Long: `Remove unused Docker resources of one type from a server: images, containers,
volumes, networks, build-cache, or system (every type the server's system
cleanup covers). all widens the prune, for example to every unused image
rather than only dangling ones. Removal cannot be undone. Volume prunes are
refused through MCP because they destroy data. Needs the
docker.maintenance.write permission.

Without yes the result lists exactly the items the prune removes and changes
nothing.`,
	Args:        cobra.ExactArgs(1),
	RunE:        runMaintenancePrune,
	Annotations: mcpMetadata("confirm-write", "type|images, containers, volumes, networks, build-cache or system"),
}

var maintenanceDeleteCmd = &cobra.Command{
	Use:   "delete <type> <id>",
	Short: "Remove one Docker resource",
	Long: `Remove one Docker image, container, volume or network from a server by ID or
name, as listed by info with type. Removal cannot be undone. Needs the
docker.maintenance.write permission.

Without yes the result describes the item that would be removed and changes
nothing.`,
	Args:        cobra.ExactArgs(2),
	RunE:        runMaintenanceDelete,
	Annotations: mcpMetadata("confirm-write", "type|image, container, volume or network", "id|ID or name of the resource"),
}

var maintenanceTypes = []string{"images", "containers", "volumes", "networks", "build-cache"}

func init() {
	rootCmd.AddCommand(maintenanceCmd)
	maintenanceCmd.AddCommand(maintenanceInfoCmd, maintenancePermissionsCmd, maintenancePruneCmd, maintenanceDeleteCmd)
	for _, command := range []*cobra.Command{maintenanceInfoCmd, maintenancePermissionsCmd, maintenancePruneCmd, maintenanceDeleteCmd} {
		addServerIDFlag(command, false)
	}
	maintenanceInfoCmd.Flags().String("type", "", "images, containers, volumes, networks or build-cache: list that type's items")
	maintenancePruneCmd.Flags().Bool("all", false, "Also remove items only a full prune removes, such as unused tagged images")
	addYesFlag(maintenancePruneCmd)
	addYesFlag(maintenanceDeleteCmd)
}

type maintenanceItem struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Size    int64  `json:"size"`
	State   string `json:"state"`
	Removal string `json:"removal"`
}

func inUse(used bool) string {
	if used {
		return "in use"
	}
	return "unused"
}

func maintenanceItems(info *berth.MaintenanceInfo, kind string) []maintenanceItem {
	var items []maintenanceItem
	switch kind {
	case "images":
		for _, image := range info.ImageSummary.Images {
			state := fmt.Sprintf("used by %d container(s)", image.Containers)
			if image.Dangling {
				state = "dangling"
			} else if image.Unused {
				state = "unused"
			}
			items = append(items, maintenanceItem{image.Id, strings.Join(image.Tags, ", "), image.Size, state, image.Removal})
		}
	case "containers":
		for _, container := range info.ContainerSummary.Containers {
			items = append(items, maintenanceItem{container.Id, container.Name, container.Size, container.State, container.Removal})
		}
	case "volumes":
		for _, volume := range info.VolumeSummary.Volumes {
			items = append(items, maintenanceItem{volume.Name, volume.Name, volume.Size, inUse(!volume.Unused), volume.Removal})
		}
	case "networks":
		for _, network := range info.NetworkSummary.Networks {
			items = append(items, maintenanceItem{network.Id, network.Name, 0, inUse(!network.Unused), network.Removal})
		}
	case "build-cache":
		for _, cache := range info.BuildCacheSummary.Cache {
			items = append(items, maintenanceItem{cache.Id, cache.Description, cache.Size, inUse(cache.InUse), cache.Removal})
		}
	}
	return items
}

func readMaintenanceInfo(cmd *cobra.Command) (int32, *berth.MaintenanceInfo, error) {
	serverID, err := getServerID(cmd)
	if err != nil {
		return 0, nil, err
	}
	c, err := newClient(cmd)
	if err != nil {
		return 0, nil, err
	}
	resp, _, err := c.API.MaintenanceAPI.ApiV1ServersServeridMaintenanceInfoGet(c.Ctx, serverID).Execute()
	if err != nil {
		return 0, nil, fmt.Errorf("failed to read Docker maintenance information: %w", err)
	}
	return serverID, &resp.Data, nil
}

func printMaintenanceItems(format output.Format, items []maintenanceItem) error {
	table := &output.TableData{Columns: []output.Column{
		{Header: "ID", Field: "id"}, {Header: "Name", Field: "name"}, {Header: "Size", Field: "size"}, {Header: "State", Field: "state"}, {Header: "Removal", Field: "removal"},
	}}
	for _, item := range items {
		table.Rows = append(table.Rows, map[string]any{"id": item.ID, "name": item.Name, "size": item.Size, "state": item.State, "removal": item.Removal})
	}
	if len(table.Rows) == 0 {
		table.Rows = []map[string]any{}
	}
	return output.NewWithColour(format, output.ColourSupported(flagNoColour)).Print(os.Stdout, table)
}

func runMaintenanceInfo(cmd *cobra.Command, _ []string) error {
	kind, _ := cmd.Flags().GetString("type")
	if kind != "" && !slices.Contains(maintenanceTypes, kind) {
		return fmt.Errorf("invalid type %q (valid: %s)", kind, strings.Join(maintenanceTypes, ", "))
	}
	format, err := getOutputFormat()
	if err != nil {
		return err
	}
	_, info, err := readMaintenanceInfo(cmd)
	if err != nil {
		return err
	}
	if kind != "" {
		return printMaintenanceItems(format, maintenanceItems(info, kind))
	}
	summary := map[string]berth.Amount{
		"images":      info.ImageSummary.Total,
		"containers":  info.ContainerSummary.Total,
		"volumes":     info.VolumeSummary.Total,
		"networks":    {Count: int32(len(info.NetworkSummary.Networks))},
		"build-cache": info.BuildCacheSummary.Total,
	}
	if format == output.FormatJSON {
		return output.NewWithColour(format, false).Print(os.Stdout, map[string]any{"system_info": info.SystemInfo, "totals": summary, "system_cleanup_covers": info.SystemCleanupCovers, "last_updated": info.LastUpdated})
	}
	system := info.SystemInfo
	fmt.Printf("Docker %s (API %s) on %s %s, kernel %s, %d CPUs, %d bytes memory\n", system.Version, system.ApiVersion, system.Os, system.Architecture, system.KernelVersion, system.Ncpu, system.TotalMemory)
	for _, kind := range maintenanceTypes {
		fmt.Printf("%s: %d, %d bytes\n", kind, summary[kind].Count, summary[kind].Size)
	}
	return nil
}

func runMaintenancePermissions(cmd *cobra.Command, _ []string) error {
	serverID, err := getServerID(cmd)
	if err != nil {
		return err
	}
	format, err := getOutputFormat()
	if err != nil {
		return err
	}
	c, err := newClient(cmd)
	if err != nil {
		return err
	}
	resp, _, err := c.API.MaintenanceAPI.ApiV1ServersServeridMaintenancePermissionsGet(c.Ctx, serverID).Execute()
	if err != nil {
		return fmt.Errorf("failed to read maintenance permissions: %w", err)
	}
	if format == output.FormatJSON {
		return output.NewWithColour(format, false).Print(os.Stdout, resp.Data)
	}
	fmt.Printf("Read: %t\nWrite: %t\n", resp.Data.Maintenance.Read, resp.Data.Maintenance.Write)
	return nil
}

func runMaintenancePrune(cmd *cobra.Command, args []string) error {
	kind := args[0]
	if kind != "system" && !slices.Contains(maintenanceTypes, kind) {
		return fmt.Errorf("invalid type %q (valid: %s, system)", kind, strings.Join(maintenanceTypes, ", "))
	}
	if kind == "volumes" && os.Getenv("BERTH_MCP_CHILD") == "1" {
		return fmt.Errorf("volume prunes destroy data and are not available through MCP; use the berth CLI or web interface")
	}
	all, _ := cmd.Flags().GetBool("all")
	skipConfirm, _ := cmd.Flags().GetBool("yes")
	serverID, info, err := readMaintenanceInfo(cmd)
	if err != nil {
		return err
	}
	kinds := []string{kind}
	if kind == "system" {
		kinds = nil
		for _, covered := range info.SystemCleanupCovers {
			kinds = append(kinds, strings.ReplaceAll(covered, "_", "-"))
		}
	}
	fmt.Printf("Prunes %s on server %d", kind, serverID)
	if all {
		fmt.Print(" with all")
	}
	fmt.Println(". It removes:")
	for _, covered := range kinds {
		var removed []maintenanceItem
		for _, item := range maintenanceItems(info, covered) {
			if item.Removal == "always" || (all && item.Removal == "with_all") {
				removed = append(removed, item)
			}
		}
		fmt.Printf("  %s: %d\n", covered, len(removed))
		for _, item := range removed {
			fmt.Printf("    - %s %s (%s, %d bytes)\n", item.ID, item.Name, item.State, item.Size)
		}
	}
	if !skipConfirm && !confirmApply() {
		fmt.Println("Cancelled.")
		return nil
	}
	c, err := newClient(cmd)
	if err != nil {
		return err
	}
	resp, _, err := c.API.MaintenanceAPI.ApiV1ServersServeridMaintenancePrunePost(c.Ctx, serverID).PruneRequest(berth.PruneRequest{Type: kind, All: all}).Execute()
	if err != nil {
		return fmt.Errorf("failed to prune %s: %w", kind, err)
	}
	if resp.Data.GetError() != "" {
		return fmt.Errorf("failed to prune %s: %s", kind, resp.Data.GetError())
	}
	fmt.Printf("Removed %d item(s), reclaiming %d bytes.\n", len(resp.Data.ItemsDeleted), resp.Data.SpaceReclaimed)
	return nil
}

func runMaintenanceDelete(cmd *cobra.Command, args []string) error {
	kind, id := args[0], args[1]
	kinds := map[string]string{"image": "images", "container": "containers", "volume": "volumes", "network": "networks"}
	if kinds[kind] == "" {
		return fmt.Errorf("invalid type %q (valid: image, container, volume, network)", kind)
	}
	skipConfirm, _ := cmd.Flags().GetBool("yes")
	serverID, info, err := readMaintenanceInfo(cmd)
	if err != nil {
		return err
	}
	var target *maintenanceItem
	for _, item := range maintenanceItems(info, kinds[kind]) {
		if item.ID == id || item.Name == id {
			target = &item
			break
		}
	}
	if target == nil {
		return fmt.Errorf("server %d has no %s %q", serverID, kind, id)
	}
	fmt.Printf("Removes %s %s %s (%s, %d bytes) from server %d. This cannot be undone.\n", kind, target.ID, target.Name, target.State, target.Size, serverID)
	if !skipConfirm && !confirmApply() {
		fmt.Println("Cancelled.")
		return nil
	}
	c, err := newClient(cmd)
	if err != nil {
		return err
	}
	resp, _, err := c.API.MaintenanceAPI.ApiV1ServersServeridMaintenanceResourceDelete(c.Ctx, serverID).DeleteRequest(berth.DeleteRequest{Type: kind, Id: target.ID}).Execute()
	if err != nil {
		return fmt.Errorf("failed to remove %s %s: %w", kind, id, err)
	}
	if !resp.Data.Success {
		return fmt.Errorf("failed to remove %s %s: %s", kind, id, resp.Data.GetError())
	}
	fmt.Printf("Removed %s %s.\n", kind, target.ID)
	return nil
}
