package cmd

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"os"
	"path"
	"time"
	"unicode/utf8"

	"github.com/Tech-Arch1tect/berth-cli/pkg/client"
	"github.com/Tech-Arch1tect/berth-cli/pkg/output"
	"github.com/spf13/cobra"
	berth "github.com/tech-arch1tect/berth-go-api-client"
)

var filesCmd = &cobra.Command{
	Use:   "files",
	Short: "Browse and edit stack files",
	Long:  `List, read and write files inside a stack directory.`,
}

var filesListCmd = &cobra.Command{
	Use:         "list [path]",
	Short:       "List a stack directory",
	Long:        "List one level of a directory inside the stack, relative to the stack directory. Omit the path for the stack directory itself.",
	Args:        cobra.RangeArgs(0, 1),
	RunE:        runFilesList,
	Annotations: mcpMetadata("read", "path?"),
}

var filesReadCmd = &cobra.Command{
	Use:   "read <path>",
	Short: "Read a stack file",
	Long: `Read a file inside the stack, relative to the stack directory. Files over
10 MB are refused. JSON output reports the encoding: utf-8 for text and base64
for binary content. Other formats write the file's bytes unchanged.`,
	Args:        cobra.ExactArgs(1),
	RunE:        runFilesRead,
	Annotations: mcpMetadata("read", "path"),
}

var filesWriteCmd = &cobra.Command{
	Use:   "write <path>",
	Short: "Write a stack file",
	Long: `Create or overwrite a file inside the stack, relative to the stack directory.
The current content is compared with the new content and the difference is
shown before anything is written. Writes apply only after confirmation or
with --yes.

Examples:
  berth-cli files write -s 1 -n my-stack .env --content "$(cat .env)"
  berth-cli files write -s 1 -n my-stack logo.png --encoding base64 --content "$(base64 -w0 logo.png)" --yes`,
	Args:        cobra.ExactArgs(1),
	RunE:        runFilesWrite,
	Annotations: mcpMetadata("confirm-write", "path"),
}

func init() {
	rootCmd.AddCommand(filesCmd)
	addServerIDFlag(filesCmd, true)
	addStackFlag(filesCmd, true)
	filesCmd.AddCommand(filesListCmd, filesReadCmd, filesWriteCmd)
	filesWriteCmd.Flags().String("content", "", "New file content")
	filesWriteCmd.MarkFlagRequired("content")
	filesWriteCmd.Flags().String("encoding", "utf-8", "Content encoding: utf-8 or base64")
	addYesFlag(filesWriteCmd)
}

func runFilesList(cmd *cobra.Command, args []string) error {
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
	dir := ""
	if len(args) > 0 {
		dir = args[0]
	}
	listing, err := listStackDirectory(c, serverID, getStackName(cmd), dir)
	if err != nil {
		return err
	}
	printer := output.NewWithColour(format, output.ColourSupported(flagNoColour))
	if format == output.FormatJSON {
		return printer.Print(os.Stdout, listing)
	}
	if len(listing.Entries) == 0 {
		return printer.PrintEmpty(os.Stdout, "No files found.")
	}
	table := &output.TableData{
		Columns: []output.Column{
			{Header: "Name", Field: "name"},
			{Header: "Type", Field: "type"},
			{Header: "Size", Field: "size"},
			{Header: "Mode", Field: "mode"},
			{Header: "Owner", Field: "owner"},
			{Header: "Modified", Field: "modified"},
		},
	}
	for _, entry := range listing.Entries {
		kind := "file"
		if entry.IsDirectory {
			kind = "directory"
		}
		owner := "unknown"
		if entry.Owner != nil && *entry.Owner != "" {
			owner = *entry.Owner
		}
		table.Rows = append(table.Rows, map[string]any{
			"name": entry.Name, "type": kind, "size": entry.Size, "mode": entry.Mode,
			"owner": owner, "modified": entry.ModTime.Format(time.RFC3339),
		})
	}
	return printer.Print(os.Stdout, table)
}

func runFilesRead(cmd *cobra.Command, args []string) error {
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
	file, content, err := readStackFile(c, serverID, getStackName(cmd), args[0])
	if err != nil {
		return err
	}
	if format == output.FormatJSON {
		return output.New(format).Print(os.Stdout, file)
	}
	_, err = os.Stdout.Write(content)
	return err
}

func runFilesWrite(cmd *cobra.Command, args []string) error {
	serverID, err := getServerID(cmd)
	if err != nil {
		return err
	}
	filePath := args[0]
	name := path.Base(filePath)
	if filePath == "" || name == "." || name == "/" || name == ".." {
		return fmt.Errorf("path must name a file")
	}
	content, _ := cmd.Flags().GetString("content")
	encoding, _ := cmd.Flags().GetString("encoding")
	replacement := []byte(content)
	switch encoding {
	case "utf-8":
	case "base64":
		replacement, err = base64.StdEncoding.DecodeString(content)
		if err != nil {
			return fmt.Errorf("content is not valid base64: %w", err)
		}
	default:
		return fmt.Errorf("invalid encoding %q (valid: utf-8, base64)", encoding)
	}
	skipConfirm, _ := cmd.Flags().GetBool("yes")
	c, err := newClient(cmd)
	if err != nil {
		return err
	}
	stackName := getStackName(cmd)
	dir := path.Dir(filePath)
	if dir == "." {
		dir = ""
	}
	listing, err := listStackDirectory(c, serverID, stackName, dir)
	if err != nil {
		return err
	}
	exists := false
	for _, entry := range listing.Entries {
		if entry.Name == name {
			if entry.IsDirectory {
				return fmt.Errorf("%s is a directory", filePath)
			}
			exists = true
		}
	}
	if exists {
		_, current, err := readStackFile(c, serverID, stackName, filePath)
		if err != nil {
			return fmt.Errorf("cannot preview the write: %w", err)
		}
		switch {
		case bytes.Equal(current, replacement):
			fmt.Println("No changes detected.")
		case !utf8.Valid(current) || !utf8.Valid(replacement):
			fmt.Printf("Binary content changes from %d to %d bytes.\n", len(current), len(replacement))
		case len(lineDiff(string(current), string(replacement))) == 0:
			fmt.Println("Only leading or trailing whitespace changes.")
		default:
			displayDiff(string(current), string(replacement))
		}
	} else {
		fmt.Printf("Creates %s (%d bytes).\n", filePath, len(replacement))
		if utf8.Valid(replacement) && len(lineDiff("", string(replacement))) > 0 {
			displayDiff("", string(replacement))
		}
	}
	if !skipConfirm && !confirmApply() {
		fmt.Println("Cancelled.")
		return nil
	}
	request := berth.NewWriteFileRequest(content, filePath)
	request.SetEncoding(encoding)
	resp, _, err := c.API.FilesAPI.ApiV1ServersServeridStacksStacknameFilesWritePost(c.Ctx, serverID, stackName).WriteFileRequest(*request).Execute()
	if err != nil {
		return fmt.Errorf("failed to write %s: %w", filePath, err)
	}
	if !resp.Success {
		return fmt.Errorf("failed to write %s: API returned success=false", filePath)
	}
	fmt.Printf("Wrote %s (%d bytes).\n", filePath, len(replacement))
	return nil
}

func listStackDirectory(c *client.Client, serverID int32, stackName, dir string) (*berth.DirectoryListing, error) {
	request := c.API.FilesAPI.ApiV1ServersServeridStacksStacknameFilesGet(c.Ctx, serverID, stackName)
	if dir != "" {
		request = request.FilePath(dir)
	}
	resp, _, err := request.Execute()
	if err != nil {
		return nil, fmt.Errorf("failed to list files: %w", err)
	}
	if !resp.Success {
		return nil, fmt.Errorf("failed to list files: API returned success=false")
	}
	return &resp.Data, nil
}

func readStackFile(c *client.Client, serverID int32, stackName, filePath string) (*berth.FileContent, []byte, error) {
	resp, _, err := c.API.FilesAPI.ApiV1ServersServeridStacksStacknameFilesReadGet(c.Ctx, serverID, stackName).FilePath(filePath).Execute()
	if err != nil {
		return nil, nil, fmt.Errorf("failed to read %s: %w", filePath, err)
	}
	if !resp.Success {
		return nil, nil, fmt.Errorf("failed to read %s: API returned success=false", filePath)
	}
	file := resp.Data
	switch file.Encoding {
	case "utf-8":
		return &file, []byte(file.Content), nil
	case "base64":
		content, err := base64.StdEncoding.DecodeString(file.Content)
		if err != nil {
			return nil, nil, fmt.Errorf("failed to read %s: invalid base64 content: %w", filePath, err)
		}
		return &file, content, nil
	}
	return nil, nil, fmt.Errorf("failed to read %s: unknown encoding %q", filePath, file.Encoding)
}
