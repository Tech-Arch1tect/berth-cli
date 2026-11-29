package cmd

import (
	"fmt"
	"os"
	"time"

	"github.com/Tech-Arch1tect/berth-cli/pkg/output"
	"github.com/spf13/cobra"
)

var backupsDeleteCmd = &cobra.Command{
	Use:   "delete <backup-id>",
	Short: "Delete a backup run",
	Long: `Delete one backup run of a stack: its snapshots are removed from the server's
backup repository, reclaiming space, and its record is dropped. This cannot be
undone. Needs the backups.manage permission.

Without yes the result describes the backup that would be deleted and changes
nothing.`,
	Args:        cobra.ExactArgs(1),
	RunE:        runBackupsDelete,
	Annotations: mcpMetadata("confirm-write", backupIDPositional),
}

var backupsRebuildCmd = &cobra.Command{
	Use:   "rebuild",
	Short: "Rebuild a stack's backup history from its repository",
	Long: `Read the stack's backup repository and add any backup runs that exist there
but are missing from the backup history. Existing history is never changed.
Reports how many runs the repository holds and how many were added. Needs the
backups.manage permission and backups enabled on the server.`,
	Args:        cobra.NoArgs,
	RunE:        runBackupsRebuild,
	Annotations: mcpMetadata("write"),
}

func init() {
	backupsCmd.AddCommand(backupsDeleteCmd, backupsRebuildCmd)
	for _, command := range []*cobra.Command{backupsDeleteCmd, backupsRebuildCmd} {
		addServerIDFlag(command, false)
		addStackFlag(command, false)
	}
	addYesFlag(backupsDeleteCmd)
}

func runBackupsDelete(cmd *cobra.Command, args []string) error {
	serverID, err := getServerID(cmd)
	if err != nil {
		return err
	}
	stackName := getStackName(cmd)
	backupID := args[0]
	if stackName == "" || backupID == "" {
		return fmt.Errorf("stack name and backup ID must not be empty")
	}
	skipConfirm, _ := cmd.Flags().GetBool("yes")
	c, err := newClient(cmd)
	if err != nil {
		return err
	}
	runResp, _, err := c.API.BackupsAPI.ApiV1ServersServeridStacksStacknameBackupsBackupidGet(c.Ctx, serverID, stackName, backupID).Execute()
	if err != nil {
		return fmt.Errorf("failed to read backup: %w", err)
	}
	run := runResp.Data
	fmt.Printf("Deletes backup %s of stack %s, taken %s, status %s", run.Id, stackName, run.StartedAt.Format(time.RFC3339), run.Status)
	if run.GetLabel() != "" {
		fmt.Printf(", label %q", run.GetLabel())
	}
	fmt.Println(", with its components:")
	for _, component := range run.Components {
		fmt.Printf("  - %s (%s): %s\n", component.Id, component.Kind, componentTarget(component))
	}
	fmt.Println("Its snapshots are removed from the backup repository; this cannot be undone.")
	if !skipConfirm && !confirmApply() {
		fmt.Println("Cancelled.")
		return nil
	}
	if _, _, err := c.API.BackupsAPI.ApiV1ServersServeridStacksStacknameBackupsBackupidDelete(c.Ctx, serverID, stackName, backupID).Execute(); err != nil {
		return fmt.Errorf("failed to delete backup: %w", err)
	}
	fmt.Printf("Deleted backup %s.\n", run.Id)
	return nil
}

func runBackupsRebuild(cmd *cobra.Command, _ []string) error {
	serverID, err := getServerID(cmd)
	if err != nil {
		return err
	}
	stackName := getStackName(cmd)
	if stackName == "" {
		return fmt.Errorf("stack name must not be empty")
	}
	format, err := getOutputFormat()
	if err != nil {
		return err
	}
	c, err := newClient(cmd)
	if err != nil {
		return err
	}
	resp, _, err := c.API.BackupsAPI.ApiV1ServersServeridStacksStacknameBackupsRebuildPost(c.Ctx, serverID, stackName).Execute()
	if err != nil {
		return fmt.Errorf("failed to rebuild backup history: %w", err)
	}
	if format == output.FormatJSON {
		return output.NewWithColour(format, output.ColourSupported(flagNoColour)).Print(os.Stdout, resp.Data)
	}
	fmt.Printf("The repository holds %d backup run(s); %d were missing from the history and have been added.\n", resp.Data.RunsInRepository, resp.Data.RunsAdded)
	for _, line := range resp.Data.Output {
		fmt.Println(line)
	}
	return nil
}
