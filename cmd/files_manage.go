package cmd

import (
	"fmt"
	"os"
	"path"
	"strconv"
	"strings"

	"github.com/Tech-Arch1tect/berth-cli/pkg/client"
	"github.com/Tech-Arch1tect/berth-cli/pkg/output"
	"github.com/spf13/cobra"
	berth "github.com/tech-arch1tect/berth-go-api-client"
)

const filesPreviewHelp = "Without yes the result states what would change and changes nothing."

var filesStatsCmd = &cobra.Command{
	Use:   "stats [path]",
	Short: "Show a directory's most common owner, group and mode",
	Long: `Show the most common owner, group and permission mode among a directory's
entries, relative to the stack directory: useful defaults for chown and
chmod.`,
	Args:        cobra.RangeArgs(0, 1),
	RunE:        runFilesStats,
	Annotations: mcpMetadata("read", "path?|Directory relative to the stack directory; omit it for the stack directory itself"),
}

var filesMkdirCmd = &cobra.Command{
	Use:         "mkdir <path>",
	Short:       "Create a directory in a stack",
	Long:        "Create a directory inside the stack, relative to the stack directory, with any missing parents. " + filesPreviewHelp,
	Args:        cobra.ExactArgs(1),
	RunE:        runFilesMkdir,
	Annotations: mcpMetadata("confirm-write", "path|Directory to create, relative to the stack directory"),
}

var filesRenameCmd = &cobra.Command{
	Use:   "rename <from> <to>",
	Short: "Move or rename a file or directory in a stack",
	Long: `Move or rename a file or directory inside the stack. The destination must not
exist: nothing is overwritten. The stack directory itself cannot be moved. ` + filesPreviewHelp,
	Args:        cobra.ExactArgs(2),
	RunE:        runFilesRename,
	Annotations: mcpMetadata("confirm-write", "from|Existing path, relative to the stack directory", "to|New path, relative to the stack directory; must not exist"),
}

var filesCopyCmd = &cobra.Command{
	Use:   "copy <from> <to>",
	Short: "Copy a file or directory in a stack",
	Long: `Copy a file or a whole directory inside the stack. The destination must not
exist: nothing is overwritten. The stack directory itself cannot be copied. ` + filesPreviewHelp,
	Args:        cobra.ExactArgs(2),
	RunE:        runFilesCopy,
	Annotations: mcpMetadata("confirm-write", "from|Existing path, relative to the stack directory", "to|Destination path, relative to the stack directory; must not exist"),
}

var filesChmodCmd = &cobra.Command{
	Use:   "chmod <path> <mode>",
	Short: "Change the permission mode of a file or directory",
	Long: `Change the permission mode of a file or directory inside the stack, and with
recursive of everything beneath a directory. The stack directory itself can
only be changed without recursive. ` + filesPreviewHelp,
	Args:        cobra.ExactArgs(2),
	RunE:        runFilesChmod,
	Annotations: mcpMetadata("confirm-write", "path|File or directory, relative to the stack directory", "mode|Octal permission mode, for example 644 or 0755"),
}

var filesChownCmd = &cobra.Command{
	Use:   "chown <path>",
	Short: "Change the owner or group of a file or directory",
	Long: `Change the numeric owner and/or group of a file or directory inside the stack,
and with recursive of everything beneath a directory. The stack directory
itself can only be changed without recursive. ` + filesPreviewHelp,
	Args:        cobra.ExactArgs(1),
	RunE:        runFilesChown,
	Annotations: mcpMetadata("confirm-write", "path|File or directory, relative to the stack directory"),
}

var filesDeleteCmd = &cobra.Command{
	Use:   "delete <path>",
	Short: "Delete a file or directory from a stack",
	Long: `Delete a file, or a directory with everything beneath it, inside the stack.
The stack directory itself cannot be deleted. The preview names the file and
its size, or lists the entries directly inside the directory. ` + filesPreviewHelp,
	Args:        cobra.ExactArgs(1),
	RunE:        runFilesDelete,
	Annotations: mcpMetadata("confirm-write", "path|File or directory to delete, relative to the stack directory"),
}

func init() {
	filesCmd.AddCommand(filesStatsCmd, filesMkdirCmd, filesRenameCmd, filesCopyCmd, filesChmodCmd, filesChownCmd, filesDeleteCmd)
	for _, command := range []*cobra.Command{filesMkdirCmd, filesRenameCmd, filesCopyCmd, filesChmodCmd, filesChownCmd, filesDeleteCmd} {
		addYesFlag(command)
	}
	filesChmodCmd.Flags().Bool("recursive", false, "Apply to everything beneath the directory too")
	filesChownCmd.Flags().Bool("recursive", false, "Apply to everything beneath the directory too")
	filesChownCmd.Flags().Int32("owner-id", -1, "Numeric owner ID; omit or -1 to leave the owner unchanged")
	filesChownCmd.Flags().Int32("group-id", -1, "Numeric group ID; omit or -1 to leave the group unchanged")
}

func isStackRoot(p string) bool {
	return path.Clean("/"+p) == "/"
}

func refuseStackRoot(p, action string) error {
	if isStackRoot(p) {
		return fmt.Errorf("the stack directory itself cannot be the target of %s", action)
	}
	return nil
}

func stackPathEntry(c *client.Client, serverID int32, stackName, p string) (*berth.FileEntry, error) {
	clean := path.Clean("/" + p)
	parent := path.Dir(clean)
	listing, err := listStackDirectory(c, serverID, stackName, parent)
	if err != nil {
		if parent == "/" {
			return nil, err
		}
		if parentEntry, parentErr := stackPathEntry(c, serverID, stackName, parent); parentErr == nil && parentEntry == nil {
			return nil, nil
		}
		return nil, err
	}
	for i := range listing.Entries {
		if listing.Entries[i].Name == path.Base(clean) {
			return &listing.Entries[i], nil
		}
	}
	return nil, nil
}

func describeEntry(entry *berth.FileEntry) string {
	if entry.IsDirectory {
		return "directory"
	}
	return fmt.Sprintf("file, %d bytes", entry.Size)
}

type filesAction struct {
	cmd     *cobra.Command
	client  *client.Client
	server  int32
	stack   string
	confirm bool
}

func newFilesAction(cmd *cobra.Command) (*filesAction, error) {
	serverID, err := getServerID(cmd)
	if err != nil {
		return nil, err
	}
	stackName := getStackName(cmd)
	if stackName == "" {
		return nil, fmt.Errorf("stack name must not be empty")
	}
	c, err := newClient(cmd)
	if err != nil {
		return nil, err
	}
	yes, _ := cmd.Flags().GetBool("yes")
	return &filesAction{cmd: cmd, client: c, server: serverID, stack: stackName, confirm: yes}, nil
}

func (a *filesAction) proceed() bool {
	if !a.confirm && !confirmApply() {
		fmt.Println("Cancelled.")
		return false
	}
	return true
}

func (a *filesAction) existing(p string) (*berth.FileEntry, error) {
	entry, err := stackPathEntry(a.client, a.server, a.stack, p)
	if err != nil {
		return nil, err
	}
	if entry == nil {
		return nil, fmt.Errorf("%s does not exist", p)
	}
	return entry, nil
}

func (a *filesAction) free(p string) error {
	entry, err := stackPathEntry(a.client, a.server, a.stack, p)
	if err != nil {
		return err
	}
	if entry != nil {
		return fmt.Errorf("%s already exists", p)
	}
	return nil
}

func fileMessageResult(resp *berth.ResponseFileMessageData, err error, action string) error {
	if err != nil {
		return fmt.Errorf("failed to %s: %w", action, err)
	}
	if !resp.Success {
		return fmt.Errorf("failed to %s: API returned success=false", action)
	}
	return nil
}

func runFilesStats(cmd *cobra.Command, args []string) error {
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
	request := c.API.FilesAPI.ApiV1ServersServeridStacksStacknameFilesStatsGet(c.Ctx, serverID, getStackName(cmd))
	if len(args) == 1 && !isStackRoot(args[0]) {
		request = request.FilePath(args[0])
	}
	resp, _, err := request.Execute()
	if err != nil {
		return fmt.Errorf("failed to read directory statistics: %w", err)
	}
	if !resp.Success {
		return fmt.Errorf("failed to read directory statistics: API returned success=false")
	}
	if format == output.FormatJSON {
		return output.New(format).Print(os.Stdout, resp.Data)
	}
	stats := resp.Data
	_, err = fmt.Printf("Most common owner %d (%s), group %d (%s), mode %s\n", stats.MostCommonOwner, stats.GetOwnerName(), stats.MostCommonGroup, stats.GetGroupName(), stats.MostCommonMode)
	return err
}

func runFilesMkdir(cmd *cobra.Command, args []string) error {
	a, err := newFilesAction(cmd)
	if err != nil {
		return err
	}
	if err := refuseStackRoot(args[0], "mkdir"); err != nil {
		return err
	}
	if err := a.free(args[0]); err != nil {
		return err
	}
	fmt.Printf("Creates directory %s.\n", args[0])
	if !a.proceed() {
		return nil
	}
	resp, _, err := a.client.API.FilesAPI.ApiV1ServersServeridStacksStacknameFilesMkdirPost(a.client.Ctx, a.server, a.stack).
		CreateDirectoryRequest(berth.CreateDirectoryRequest{Path: args[0]}).Execute()
	if err := fileMessageResult(resp, err, "create the directory"); err != nil {
		return err
	}
	fmt.Printf("Created directory %s.\n", args[0])
	return nil
}

func runFilesMoveOrCopy(cmd *cobra.Command, args []string, verb string) error {
	from, to := args[0], args[1]
	if err := refuseStackRoot(from, "a "+verb); err != nil {
		return err
	}
	if err := refuseStackRoot(to, "a "+verb); err != nil {
		return err
	}
	a, err := newFilesAction(cmd)
	if err != nil {
		return err
	}
	source, err := a.existing(from)
	if err != nil {
		return err
	}
	if err := a.free(to); err != nil {
		return err
	}
	if verb == "copy" {
		fmt.Printf("Copies %s (%s) to %s.\n", from, describeEntry(source), to)
	} else {
		fmt.Printf("Moves %s (%s) to %s.\n", from, describeEntry(source), to)
	}
	if !a.proceed() {
		return nil
	}
	var resp *berth.ResponseFileMessageData
	if verb == "copy" {
		resp, _, err = a.client.API.FilesAPI.ApiV1ServersServeridStacksStacknameFilesCopyPost(a.client.Ctx, a.server, a.stack).
			CopyRequest(berth.CopyRequest{SourcePath: from, TargetPath: to}).Execute()
	} else {
		resp, _, err = a.client.API.FilesAPI.ApiV1ServersServeridStacksStacknameFilesRenamePost(a.client.Ctx, a.server, a.stack).
			RenameRequest(berth.RenameRequest{OldPath: from, NewPath: to}).Execute()
	}
	if err := fileMessageResult(resp, err, verb+" "+from); err != nil {
		return err
	}
	if verb == "copy" {
		fmt.Printf("Copied %s to %s.\n", from, to)
	} else {
		fmt.Printf("Moved %s to %s.\n", from, to)
	}
	return nil
}

func runFilesRename(cmd *cobra.Command, args []string) error {
	return runFilesMoveOrCopy(cmd, args, "rename")
}

func runFilesCopy(cmd *cobra.Command, args []string) error {
	return runFilesMoveOrCopy(cmd, args, "copy")
}

func recursiveScope(recursive bool, entry *berth.FileEntry) string {
	if recursive && entry.IsDirectory {
		return " and everything beneath it"
	}
	return ""
}

func runFilesChmod(cmd *cobra.Command, args []string) error {
	target, mode := args[0], args[1]
	if parsed, err := strconv.ParseUint(mode, 8, 32); err != nil || parsed > 0o7777 {
		return fmt.Errorf("invalid mode %q: use an octal mode such as 644 or 0755", mode)
	}
	recursive, _ := cmd.Flags().GetBool("recursive")
	if recursive {
		if err := refuseStackRoot(target, "a recursive chmod"); err != nil {
			return err
		}
	}
	a, err := newFilesAction(cmd)
	if err != nil {
		return err
	}
	var entry *berth.FileEntry
	if isStackRoot(target) {
		entry = &berth.FileEntry{IsDirectory: true, Mode: "unknown"}
	} else if entry, err = a.existing(target); err != nil {
		return err
	}
	fmt.Printf("Changes the mode of %s%s from %s to %s.\n", target, recursiveScope(recursive, entry), entry.Mode, mode)
	if !a.proceed() {
		return nil
	}
	resp, _, err := a.client.API.FilesAPI.ApiV1ServersServeridStacksStacknameFilesChmodPost(a.client.Ctx, a.server, a.stack).
		ChmodRequest(berth.ChmodRequest{Path: target, Mode: mode, Recursive: &recursive}).Execute()
	if err := fileMessageResult(resp, err, "change the mode of "+target); err != nil {
		return err
	}
	fmt.Printf("Changed the mode of %s to %s.\n", target, mode)
	return nil
}

func runFilesChown(cmd *cobra.Command, args []string) error {
	target := args[0]
	owner, _ := cmd.Flags().GetInt32("owner-id")
	group, _ := cmd.Flags().GetInt32("group-id")
	if owner < -1 || group < -1 || (owner == -1 && group == -1) {
		return fmt.Errorf("give owner-id and/or group-id as a non-negative number")
	}
	recursive, _ := cmd.Flags().GetBool("recursive")
	if recursive {
		if err := refuseStackRoot(target, "a recursive chown"); err != nil {
			return err
		}
	}
	a, err := newFilesAction(cmd)
	if err != nil {
		return err
	}
	var entry *berth.FileEntry
	if isStackRoot(target) {
		entry = &berth.FileEntry{IsDirectory: true}
	} else if entry, err = a.existing(target); err != nil {
		return err
	}
	request := berth.ChownRequest{Path: target, Recursive: &recursive}
	var changes, applied []string
	if owner >= 0 {
		request.SetOwnerId(owner)
		changes = append(changes, fmt.Sprintf("the owner from %s to %d", idOrUnknown(entry.OwnerId), owner))
		applied = append(applied, fmt.Sprintf("the owner to %d", owner))
	}
	if group >= 0 {
		request.SetGroupId(group)
		changes = append(changes, fmt.Sprintf("the group from %s to %d", idOrUnknown(entry.GroupId), group))
		applied = append(applied, fmt.Sprintf("the group to %d", group))
	}
	fmt.Printf("Changes %s of %s%s.\n", strings.Join(changes, " and "), target, recursiveScope(recursive, entry))
	if !a.proceed() {
		return nil
	}
	resp, _, err := a.client.API.FilesAPI.ApiV1ServersServeridStacksStacknameFilesChownPost(a.client.Ctx, a.server, a.stack).
		ChownRequest(request).Execute()
	if err := fileMessageResult(resp, err, "change the owner of "+target); err != nil {
		return err
	}
	fmt.Printf("Changed %s of %s.\n", strings.Join(applied, " and "), target)
	return nil
}

func idOrUnknown(id *int32) string {
	if id == nil {
		return "unknown"
	}
	return strconv.Itoa(int(*id))
}

func runFilesDelete(cmd *cobra.Command, args []string) error {
	target := args[0]
	if err := refuseStackRoot(target, "a delete"); err != nil {
		return err
	}
	a, err := newFilesAction(cmd)
	if err != nil {
		return err
	}
	entry, err := a.existing(target)
	if err != nil {
		return err
	}
	if entry.IsDirectory {
		listing, err := listStackDirectory(a.client, a.server, a.stack, target)
		if err != nil {
			return err
		}
		noun := "entries"
		if len(listing.Entries) == 1 {
			noun = "entry"
		}
		fmt.Printf("Deletes directory %s and everything beneath it. It directly contains %d %s:\n", target, len(listing.Entries), noun)
		for _, child := range listing.Entries {
			fmt.Printf("  - %s (%s)\n", child.Name, describeEntry(&child))
		}
	} else {
		fmt.Printf("Deletes %s (%s).\n", target, describeEntry(entry))
	}
	if !a.proceed() {
		return nil
	}
	resp, _, err := a.client.API.FilesAPI.ApiV1ServersServeridStacksStacknameFilesDeleteDelete(a.client.Ctx, a.server, a.stack).
		DeleteRequest2(berth.DeleteRequest2{Path: target}).Execute()
	if err := fileMessageResult(resp, err, "delete "+target); err != nil {
		return err
	}
	fmt.Printf("Deleted %s.\n", target)
	return nil
}
