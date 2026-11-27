package cmd

import (
	"fmt"
	"os"
	"time"

	"github.com/Tech-Arch1tect/berth-cli/pkg/output"
	"github.com/spf13/cobra"
	berth "github.com/tech-arch1tect/berth-go-api-client"
)

var imageUpdatesCmd = &cobra.Command{
	Use:   "image-updates",
	Short: "List containers with a newer image available",
	Long: `List containers whose image has a newer version in its registry, across every
accessible server or on one server. Each entry names the server, stack,
container and current image, with when the registry was last checked. Only
containers with an update available are listed; an empty list means none were
found at the last check. Apply an update by pulling and recreating the stack
with the Docker operations.`,
	Args:        cobra.NoArgs,
	RunE:        runImageUpdates,
	Annotations: mcpMetadata("read"),
}

func init() {
	rootCmd.AddCommand(imageUpdatesCmd)
	imageUpdatesCmd.Flags().StringP("server-id", "s", "", "Server ID; omit to list every accessible server")
}

func runImageUpdates(cmd *cobra.Command, _ []string) error {
	var serverID int32
	if cmd.Flags().Changed("server-id") {
		var err error
		if serverID, err = getServerID(cmd); err != nil {
			return err
		}
	}
	format, err := getOutputFormat()
	if err != nil {
		return err
	}
	c, err := newClient(cmd)
	if err != nil {
		return err
	}
	var resp *berth.ResponseImageUpdatesData
	if serverID != 0 {
		resp, _, err = c.API.ImageUpdatesAPI.ApiV1ServersServeridImageUpdatesGet(c.Ctx, serverID).Execute()
	} else {
		resp, _, err = c.API.ImageUpdatesAPI.ApiV1ImageUpdatesGet(c.Ctx).Execute()
	}
	if err != nil {
		return fmt.Errorf("failed to list image updates: %w", err)
	}
	if !resp.Success {
		return fmt.Errorf("failed to list image updates: API returned success=false")
	}
	updates := resp.Data.Updates
	if updates == nil {
		updates = []berth.ImageUpdate{}
	}
	printer := output.NewWithColour(format, output.ColourSupported(flagNoColour))
	if format == output.FormatJSON {
		return printer.Print(os.Stdout, updates)
	}
	if len(updates) == 0 {
		return printer.PrintEmpty(os.Stdout, "No image updates available.")
	}
	table := &output.TableData{
		Columns: []output.Column{
			{Header: "Server ID", Field: "server_id"},
			{Header: "Stack", Field: "stack"},
			{Header: "Container", Field: "container"},
			{Header: "Image", Field: "image"},
			{Header: "Last Checked", Field: "checked"},
		},
	}
	for _, update := range updates {
		checked := "n/a"
		if at := update.LastCheckedAt.Get(); at != nil {
			checked = at.Format(time.RFC3339)
		}
		table.Rows = append(table.Rows, map[string]any{
			"server_id": update.ServerId, "stack": update.StackName, "container": update.ContainerName,
			"image": update.CurrentImageName, "checked": checked,
		})
	}
	return printer.Print(os.Stdout, table)
}
