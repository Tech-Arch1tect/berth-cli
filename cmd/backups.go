package cmd

import (
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/Tech-Arch1tect/berth-cli/pkg/output"
	"github.com/spf13/cobra"
)

var backupsCmd = &cobra.Command{
	Use:         "backups",
	Short:       "Read stack backups",
	Annotations: mcpTransportMetadata(),
}

var backupsCoverageCmd = &cobra.Command{
	Use:   "coverage",
	Short: "Show backup coverage across servers",
	Long: `Show, for every accessible server, whether backups are enabled and configured,
and for each stack whose backups the caller may read: how many backup runs it
has and its latest run. Stacks that have never been backed up are included, as
are stacks whose directory no longer exists but whose backups remain. A server
that could not be reached is listed with its error.`,
	Args:        cobra.NoArgs,
	RunE:        runBackupsCoverage,
	Annotations: mcpMetadata("read"),
}

var backupsListCmd = &cobra.Command{
	Use:   "list",
	Short: "List a stack's backup runs",
	Long: `List a stack's backup runs, newest first: status, whether the backup was
verified, its size, bytes added, and how many components it holds and how many
had errors. The result also says whether backups are enabled and configured for
the stack's server, and the total number of runs; use limit and offset to page
through them. Read one run in full with the show command.`,
	Args:        cobra.NoArgs,
	RunE:        runBackupsList,
	Annotations: mcpMetadata("read"),
}

var backupsShowCmd = &cobra.Command{
	Use:   "show <backup-id>",
	Short: "Show one backup run",
	Long: `Show one backup run of a stack: status, timing, verification, restic version
and error, each component's snapshot (kind, service, volume or path, files new,
changed and unmodified, bytes processed and added, and any error), and the
mounts that were skipped with the reason. Component IDs are what the files
command takes to browse a backup.`,
	Args:        cobra.ExactArgs(1),
	RunE:        runBackupsShow,
	Annotations: mcpMetadata("read", backupIDPositional),
}

var backupsFilesCmd = &cobra.Command{
	Use:   "files <backup-id> [path]",
	Short: "List files inside a backup",
	Long: `List one directory level inside a backup component: each entry's name, type,
size and modification time. Reading backup contents needs both backup and file
read access to the stack.`,
	Args:        cobra.RangeArgs(1, 2),
	RunE:        runBackupsFiles,
	Annotations: mcpMetadata("read", backupIDPositional, "path?|Directory inside the component; omit it for the component root"),
}

const backupIDPositional = "backup-id|Backup run ID from the backup list"

func init() {
	rootCmd.AddCommand(backupsCmd)
	backupsCmd.AddCommand(backupsCoverageCmd, backupsListCmd, backupsShowCmd, backupsFilesCmd)
	for _, command := range []*cobra.Command{backupsListCmd, backupsShowCmd, backupsFilesCmd} {
		addServerIDFlag(command, false)
		addStackFlag(command, false)
	}
	backupsListCmd.Flags().Int32("limit", 20, "Number of runs to return (1 to 100)")
	backupsListCmd.Flags().Int32("offset", 0, "Number of newer runs to skip")
	backupsFilesCmd.Flags().String("component", "", "Component ID from the backup's details (required)")
	backupsFilesCmd.MarkFlagRequired("component")
}

func formatBackupTime(at *time.Time) string {
	if at == nil {
		return "n/a"
	}
	return at.Format(time.RFC3339)
}

func runBackupsCoverage(cmd *cobra.Command, _ []string) error {
	format, err := getOutputFormat()
	if err != nil {
		return err
	}
	c, err := newClient(cmd)
	if err != nil {
		return err
	}
	resp, _, err := c.API.BackupsAPI.ApiV1BackupsGet(c.Ctx).Execute()
	if err != nil {
		return fmt.Errorf("failed to read backup coverage: %w", err)
	}
	if !resp.Success {
		return fmt.Errorf("failed to read backup coverage: API returned success=false")
	}
	printer := output.NewWithColour(format, output.ColourSupported(flagNoColour))
	if format == output.FormatJSON {
		return printer.Print(os.Stdout, resp.Data)
	}
	table := &output.TableData{
		Columns: []output.Column{
			{Header: "Server ID", Field: "server_id"},
			{Header: "Server", Field: "server"},
			{Header: "Stack", Field: "stack"},
			{Header: "Runs", Field: "runs"},
			{Header: "Latest", Field: "latest"},
			{Header: "Note", Field: "note"},
		},
	}
	for _, server := range resp.Data.Servers {
		note := ""
		switch {
		case server.GetError() != "":
			note = server.GetError()
		case !server.Enabled:
			note = "backups disabled"
		case !server.Configured:
			note = "backups not configured"
		}
		if len(server.Stacks) == 0 {
			table.Rows = append(table.Rows, map[string]any{"server_id": server.ServerId, "server": server.ServerName, "stack": "n/a", "runs": "n/a", "latest": "n/a", "note": note})
		}
		for _, stack := range server.Stacks {
			latest := "never"
			if run := stack.LatestRun.Get(); run != nil {
				latest = fmt.Sprintf("%s %s", run.Status, run.StartedAt.Format(time.RFC3339))
			}
			stackNote := note
			if !stack.StackExists {
				stackNote = strings.TrimPrefix(note+"; directory no longer exists", "; ")
			}
			table.Rows = append(table.Rows, map[string]any{
				"server_id": server.ServerId, "server": server.ServerName, "stack": stack.StackName,
				"runs": stack.RunCount, "latest": latest, "note": stackNote,
			})
		}
	}
	if len(table.Rows) == 0 {
		return printer.PrintEmpty(os.Stdout, "No servers found.")
	}
	return printer.Print(os.Stdout, table)
}

func runBackupsList(cmd *cobra.Command, _ []string) error {
	serverID, err := getServerID(cmd)
	if err != nil {
		return err
	}
	stackName := getStackName(cmd)
	if stackName == "" {
		return fmt.Errorf("stack name must not be empty")
	}
	limit, _ := cmd.Flags().GetInt32("limit")
	offset, _ := cmd.Flags().GetInt32("offset")
	if limit < 1 || limit > 100 {
		return fmt.Errorf("limit must be between 1 and 100")
	}
	if offset < 0 {
		return fmt.Errorf("offset must not be negative")
	}
	format, err := getOutputFormat()
	if err != nil {
		return err
	}
	c, err := newClient(cmd)
	if err != nil {
		return err
	}
	resp, _, err := c.API.BackupsAPI.ApiV1ServersServeridStacksStacknameBackupsGet(c.Ctx, serverID, stackName).Limit(limit).Offset(offset).Execute()
	if err != nil {
		return fmt.Errorf("failed to list backups: %w", err)
	}
	if !resp.Success {
		return fmt.Errorf("failed to list backups: API returned success=false")
	}
	printer := output.NewWithColour(format, output.ColourSupported(flagNoColour))
	if format == output.FormatJSON {
		return printer.Print(os.Stdout, resp.Data)
	}
	data := resp.Data
	fmt.Fprintf(os.Stdout, "Backups enabled: %t, configured: %t. Showing %d from offset %d of %d runs.\n\n", data.Enabled, data.Configured, len(data.Runs), offset, data.Total)
	if len(data.Runs) == 0 {
		return nil
	}
	table := &output.TableData{
		Columns: []output.Column{
			{Header: "ID", Field: "id"},
			{Header: "Started", Field: "started"},
			{Header: "Status", Field: "status"},
			{Header: "Verified", Field: "verified"},
			{Header: "Size (bytes)", Field: "size"},
			{Header: "Added (bytes)", Field: "added"},
			{Header: "Components", Field: "components"},
			{Header: "With Errors", Field: "errors"},
		},
	}
	for _, run := range data.Runs {
		verified := "n/a"
		if value := run.Verified.Get(); value != nil {
			verified = fmt.Sprint(*value)
		}
		table.Rows = append(table.Rows, map[string]any{
			"id": run.Id, "started": run.StartedAt.Format(time.RFC3339), "status": run.Status, "verified": verified,
			"size": run.SizeBytes, "added": run.AddedBytes, "components": run.ComponentCount, "errors": run.ComponentsWithErrors,
		})
	}
	return printer.Print(os.Stdout, table)
}

func runBackupsShow(cmd *cobra.Command, args []string) error {
	serverID, err := getServerID(cmd)
	if err != nil {
		return err
	}
	stackName := getStackName(cmd)
	if stackName == "" || args[0] == "" {
		return fmt.Errorf("stack name and backup ID must not be empty")
	}
	format, err := getOutputFormat()
	if err != nil {
		return err
	}
	c, err := newClient(cmd)
	if err != nil {
		return err
	}
	resp, _, err := c.API.BackupsAPI.ApiV1ServersServeridStacksStacknameBackupsBackupidGet(c.Ctx, serverID, stackName, args[0]).Execute()
	if err != nil {
		return fmt.Errorf("failed to read backup: %w", err)
	}
	if !resp.Success {
		return fmt.Errorf("failed to read backup: API returned success=false")
	}
	printer := output.NewWithColour(format, output.ColourSupported(flagNoColour))
	if format == output.FormatJSON {
		return printer.Print(os.Stdout, resp.Data)
	}
	run := resp.Data
	fmt.Fprintf(os.Stdout, "Backup %s (%s), started %s, finished %s\n", run.Id, run.Status, run.StartedAt.Format(time.RFC3339), formatBackupTime(run.FinishedAt.Get()))
	if value := run.Verified.Get(); value != nil {
		fmt.Fprintf(os.Stdout, "Verified: %t\n", *value)
	}
	if run.GetVerifyError() != "" {
		fmt.Fprintf(os.Stdout, "Verify error: %s\n", run.GetVerifyError())
	}
	if run.GetError() != "" {
		fmt.Fprintf(os.Stdout, "Error: %s\n", run.GetError())
	}
	fmt.Fprintln(os.Stdout)
	table := &output.TableData{
		Columns: []output.Column{
			{Header: "Component", Field: "id"},
			{Header: "Kind", Field: "kind"},
			{Header: "Source", Field: "source"},
			{Header: "New", Field: "new"},
			{Header: "Changed", Field: "changed"},
			{Header: "Unmodified", Field: "unmodified"},
			{Header: "Added (bytes)", Field: "added"},
			{Header: "Error", Field: "error"},
		},
	}
	for _, component := range run.Components {
		source := component.GetSourcePath()
		if component.GetVolumeName() != "" {
			source = component.GetVolumeName()
		}
		if component.GetService() != "" {
			source = component.GetService() + ": " + source
		}
		table.Rows = append(table.Rows, map[string]any{
			"id": component.Id, "kind": component.Kind, "source": source, "new": component.FilesNew,
			"changed": component.FilesChanged, "unmodified": component.FilesUnmodified, "added": component.BytesAdded,
			"error": component.GetError(),
		})
	}
	if err := printer.Print(os.Stdout, table); err != nil {
		return err
	}
	for _, skipped := range run.Skipped {
		fmt.Fprintf(os.Stdout, "Skipped %s %s %s: %s\n", skipped.Kind, skipped.GetService(), skipped.GetTarget(), skipped.Reason)
	}
	return nil
}

func runBackupsFiles(cmd *cobra.Command, args []string) error {
	serverID, err := getServerID(cmd)
	if err != nil {
		return err
	}
	stackName := getStackName(cmd)
	component, _ := cmd.Flags().GetString("component")
	if stackName == "" || args[0] == "" || component == "" {
		return fmt.Errorf("stack name, backup ID and component must not be empty")
	}
	format, err := getOutputFormat()
	if err != nil {
		return err
	}
	c, err := newClient(cmd)
	if err != nil {
		return err
	}
	request := c.API.BackupsAPI.ApiV1ServersServeridStacksStacknameBackupsBackupidFilesGet(c.Ctx, serverID, stackName, args[0]).Component(component)
	if len(args) == 2 {
		request = request.Path(args[1])
	}
	resp, _, err := request.Execute()
	if err != nil {
		return fmt.Errorf("failed to list backup files: %w", err)
	}
	if !resp.Success {
		return fmt.Errorf("failed to list backup files: API returned success=false")
	}
	printer := output.NewWithColour(format, output.ColourSupported(flagNoColour))
	if format == output.FormatJSON {
		return printer.Print(os.Stdout, resp.Data)
	}
	if len(resp.Data.Entries) == 0 {
		return printer.PrintEmpty(os.Stdout, "The directory is empty.")
	}
	table := &output.TableData{
		Columns: []output.Column{
			{Header: "Type", Field: "type"},
			{Header: "Name", Field: "name"},
			{Header: "Size (bytes)", Field: "size"},
			{Header: "Modified", Field: "modified"},
		},
	}
	for _, entry := range resp.Data.Entries {
		table.Rows = append(table.Rows, map[string]any{
			"type": entry.Type, "name": entry.Name, "size": entry.Size, "modified": entry.Mtime.Format(time.RFC3339),
		})
	}
	return printer.Print(os.Stdout, table)
}
