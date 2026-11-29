package cmd

import (
	"fmt"
	"strings"
	"time"

	"github.com/spf13/cobra"
	berth "github.com/tech-arch1tect/berth-go-api-client"
)

var backupsCreateCmd = &cobra.Command{
	Use:   "create",
	Short: "Take a backup of a stack",
	Long: `Take a backup of a stack: its directory and the volumes its services use,
stored in the server's backup repository. stop-mode none backs up while the
stack runs; stop stops its containers for the snapshot and pause pauses them,
both resuming afterwards. An optional label names the backup. Needs the
backups.manage permission and backups enabled on the server.`,
	Args:        cobra.NoArgs,
	RunE:        runBackupsCreate,
	Annotations: mcpMetadata("write"),
}

var backupsRestoreCmd = &cobra.Command{
	Use:   "restore <backup-id>",
	Short: "Restore a stack from a backup",
	Long: `Restore a stack from one of its backups: every component, or the components
named. Each component's target (the stack directory or a volume) is
overwritten with the backup. Files created after the backup are deleted, so
the target matches the backup exactly, unless keep-extra-files is set. A stack
with running containers is only restored with stop, which stops them for the
restore and starts them again afterwards. Needs the backups.restore
permission.

Without yes the result lists exactly what would be restored and changes
nothing. With yes the restore runs; follow and timeout work as for Docker
operations.`,
	Args:        cobra.ExactArgs(1),
	RunE:        runBackupsRestore,
	Annotations: mcpMetadata("confirm-write", backupIDPositional),
}

func init() {
	backupsCmd.AddCommand(backupsCreateCmd, backupsRestoreCmd)
	for _, command := range []*cobra.Command{backupsCreateCmd, backupsRestoreCmd} {
		addServerIDFlag(command, false)
		addStackFlag(command, false)
		command.Flags().Bool("follow", true, "Wait for the operation and return its output")
		command.Flags().Duration("timeout", time.Hour, "Maximum time to follow the operation")
	}
	backupsCreateCmd.Flags().String("stop-mode", "none", "none, stop or pause: what happens to the stack's containers during the snapshot")
	backupsCreateCmd.Flags().String("label", "", "Label for the backup")
	backupsRestoreCmd.Flags().StringArray("component", nil, "Component ID to restore (repeat for several); omit to restore every component")
	backupsRestoreCmd.Flags().Bool("stop", false, "Stop the stack's running containers for the restore and start them afterwards")
	backupsRestoreCmd.Flags().Bool("keep-extra-files", false, "Keep files created after the backup instead of deleting them")
	backupsRestoreCmd.Flags().Bool("sparse", false, "Restore sparse files as sparse")
	addYesFlag(backupsRestoreCmd)
}

func runStackOperation(cmd *cobra.Command, serverID int32, stackName string, request berth.OperationRequest) error {
	follow, _ := cmd.Flags().GetBool("follow")
	timeout, _ := cmd.Flags().GetDuration("timeout")
	if follow && timeout <= 0 {
		return fmt.Errorf("timeout must be positive")
	}
	cfg, err := loadConfig(cmd)
	if err != nil {
		return err
	}
	c, err := newCheckedClient(cfg)
	if err != nil {
		return err
	}
	operationID, err := startOperation(c, serverID, stackName, request)
	if err != nil {
		return fmt.Errorf("failed to start %s: %w", request.Command, err)
	}
	fmt.Printf("Operation started: %s\n", operationID)
	if !follow {
		return nil
	}
	return streamOperation(cfg, fmt.Sprint(serverID), stackName, operationID, timeout)
}

func runBackupsCreate(cmd *cobra.Command, _ []string) error {
	serverID, err := getServerID(cmd)
	if err != nil {
		return err
	}
	stackName := getStackName(cmd)
	if stackName == "" {
		return fmt.Errorf("stack name must not be empty")
	}
	options := []string{}
	switch stopMode, _ := cmd.Flags().GetString("stop-mode"); stopMode {
	case "none":
	case "stop", "pause":
		options = append(options, "--"+stopMode)
	default:
		return fmt.Errorf("invalid stop-mode %q (valid: none, stop, pause)", stopMode)
	}
	if label, _ := cmd.Flags().GetString("label"); cmd.Flags().Changed("label") {
		if strings.TrimSpace(label) == "" {
			return fmt.Errorf("label must not be empty")
		}
		options = append(options, "--label", label)
	}
	return runStackOperation(cmd, serverID, stackName, berth.OperationRequest{Command: "create-backup", Options: options, Services: []string{}})
}

func runBackupsRestore(cmd *cobra.Command, args []string) error {
	serverID, err := getServerID(cmd)
	if err != nil {
		return err
	}
	stackName := getStackName(cmd)
	backupID := args[0]
	if stackName == "" || backupID == "" {
		return fmt.Errorf("stack name and backup ID must not be empty")
	}
	components, _ := cmd.Flags().GetStringArray("component")
	stop, _ := cmd.Flags().GetBool("stop")
	keepExtra, _ := cmd.Flags().GetBool("keep-extra-files")
	sparse, _ := cmd.Flags().GetBool("sparse")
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
	byID := map[string]berth.Component{}
	for _, component := range run.Components {
		byID[component.Id] = component
	}
	selected := components
	if len(selected) == 0 {
		for _, component := range run.Components {
			selected = append(selected, component.Id)
		}
	}
	for _, id := range selected {
		if _, ok := byID[id]; !ok {
			return fmt.Errorf("backup %s has no component %q", backupID, id)
		}
	}
	stacks, _, err := c.API.StacksAPI.ApiV1ServersServeridStacksGet(c.Ctx, serverID).Execute()
	if err != nil {
		return fmt.Errorf("failed to read the stack's state: %w", err)
	}
	running := -1
	for _, stack := range stacks.Data.Stacks {
		if stack.Name == stackName {
			running = int(stack.RunningContainers)
		}
	}
	if running < 0 {
		return fmt.Errorf("stack %q was not found on server %d", stackName, serverID)
	}
	if running > 0 && !stop {
		return fmt.Errorf("stack %s has %d running container(s); the agent refuses to restore under a running stack, so set stop to stop them for the restore", stackName, running)
	}

	fmt.Printf("Restores stack %s from backup %s taken %s:\n", stackName, backupID, run.StartedAt.Format(time.RFC3339))
	for _, id := range selected {
		component := byID[id]
		fmt.Printf("  - %s (%s): overwrites %s\n", id, component.Kind, componentTarget(component))
	}
	if keepExtra {
		fmt.Println("Files created after the backup are kept.")
	} else {
		fmt.Println("Files created after the backup are deleted, so each target matches the backup exactly.")
	}
	if running > 0 {
		fmt.Printf("The stack's %d running container(s) are stopped for the restore and started again afterwards.\n", running)
	}
	if !skipConfirm && !confirmApply() {
		fmt.Println("Cancelled.")
		return nil
	}

	options := []string{"--backup-id", backupID}
	for _, id := range components {
		options = append(options, "--component", id)
	}
	if stop {
		options = append(options, "--stop")
	}
	if keepExtra {
		options = append(options, "--keep-extra-files")
	}
	if sparse {
		options = append(options, "--sparse")
	}
	return runStackOperation(cmd, serverID, stackName, berth.OperationRequest{Command: "restore-backup", Options: options, Services: []string{}})
}

func componentTarget(component berth.Component) string {
	target := component.GetSourcePath()
	if component.GetVolumeName() != "" {
		target = "volume " + component.GetVolumeName()
	}
	if component.GetService() != "" {
		target += " (service " + component.GetService() + ")"
	}
	return target
}
