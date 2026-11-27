package cmd

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"io"
	"os"
	"path"
	"time"
	"unicode/utf8"

	"github.com/Tech-Arch1tect/berth-cli/pkg/client"
	"github.com/Tech-Arch1tect/berth-cli/pkg/output"
	"github.com/spf13/cobra"
	berth "github.com/tech-arch1tect/berth-go-api-client"
)

const stackFileReadLimit = 10 * 1024 * 1024

var filesCmd = &cobra.Command{
	Use:   "files",
	Short: "Browse and edit stack files",
	Long:  `List, read, write and upload files inside a stack directory.`,
}

var filesListCmd = &cobra.Command{
	Use:         "list [path]",
	Short:       "List a stack directory",
	Long:        "List one level of a directory inside the stack, relative to the stack directory. Omit the path for the stack directory itself.",
	Args:        cobra.RangeArgs(0, 1),
	RunE:        runFilesList,
	Annotations: mcpMetadata("read", "path?|Directory relative to the stack directory; omit it for the stack directory itself"),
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
The content comes from the content option, or from standard input when it is
omitted. The current content is compared with the new content and the
difference is shown before anything is written; files over 10 MB are compared
by size. Writes apply only after confirmation.

Examples:
  berth-cli files write -s 1 -n my-stack .env --content "API_URL=https://example.com"
  berth-cli files write -s 1 -n my-stack .env --yes < .env
  base64 -w0 logo.png | berth-cli files write -s 1 -n my-stack logo.png --encoding base64 --yes`,
	Args:        cobra.ExactArgs(1),
	RunE:        runFilesWrite,
	Annotations: mcpMetadata("confirm-write", "path"),
}

var filesUploadCmd = &cobra.Command{
	Use:   "upload <local-path> <path>",
	Short: "Upload a local file into a stack",
	Long: `Upload a local file to a path inside the stack, relative to the stack
directory, through the same upload endpoint as the web interface, so the
agent's upload size limit applies. The upload is described before anything is
sent and applies only after confirmation.

Through MCP the local path is read by the MCP server, never by the tool
caller. Every upload must be approved by the user in the MCP client, or the
file must lie inside BERTH_MCP_UPLOAD_DIR.

Examples:
  berth-cli files upload -s 1 -n my-stack ./backup.tar.gz data/backup.tar.gz
  # - reads standard input
  berth-cli files upload -s 1 -n my-stack - data/dump.sql --yes < dump.sql`,
	Args:        cobra.ExactArgs(2),
	RunE:        runFilesUpload,
	Annotations: mcpMetadata("local-upload", "local-path", "path"),
}

func init() {
	rootCmd.AddCommand(filesCmd)
	addServerIDFlag(filesCmd, true)
	addStackFlag(filesCmd, true)
	filesCmd.AddCommand(filesListCmd, filesReadCmd, filesWriteCmd, filesUploadCmd)
	filesWriteCmd.Flags().String("content", "", "New file content (read from standard input when omitted)")
	filesWriteCmd.Flags().SetAnnotation("content", mcpStdinAnnotation, []string{"true"})
	filesWriteCmd.Flags().String("encoding", "utf-8", "Content encoding: utf-8 or base64")
	addYesFlag(filesWriteCmd)
	addYesFlag(filesUploadCmd)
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
	filePath, err := stackFilePath(args[0])
	if err != nil {
		return err
	}
	content, _ := cmd.Flags().GetString("content")
	if !cmd.Flags().Changed("content") {
		input, err := io.ReadAll(os.Stdin)
		if err != nil {
			return fmt.Errorf("failed to read content from standard input: %w", err)
		}
		content = string(input)
	}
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
	existing, createsDir, err := stackFileEntry(c, serverID, stackName, filePath)
	if err != nil {
		return err
	}
	if createsDir {
		fmt.Printf("Creates the directory %s.\n", path.Dir(filePath))
	}
	switch {
	case existing == nil:
		fmt.Printf("Creates %s (%d bytes).\n", filePath, len(replacement))
		if utf8.Valid(replacement) && len(lineDiff("", string(replacement))) > 0 {
			displayDiff("", string(replacement))
		}
	case existing.Size > stackFileReadLimit:
		fmt.Printf("Replaces %s (%d bytes) with %d bytes.\n", filePath, existing.Size, len(replacement))
	default:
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
	}
	if !skipConfirm && !confirmApply() {
		fmt.Println("Cancelled.")
		return nil
	}
	if err := writeStackFile(c, serverID, stackName, filePath, content, encoding); err != nil {
		return err
	}
	fmt.Printf("Wrote %s (%d bytes).\n", filePath, len(replacement))
	return nil
}

func runFilesUpload(cmd *cobra.Command, args []string) error {
	serverID, err := getServerID(cmd)
	if err != nil {
		return err
	}
	localPath := args[0]
	filePath, err := stackFilePath(args[1])
	if err != nil {
		return err
	}
	skipConfirm, _ := cmd.Flags().GetBool("yes")
	if localPath == "-" {
		staged, err := os.CreateTemp("", "berth-upload-*")
		if err != nil {
			return fmt.Errorf("failed to stage standard input: %w", err)
		}
		defer os.Remove(staged.Name())
		defer staged.Close()
		if _, err := io.Copy(staged, os.Stdin); err != nil {
			return fmt.Errorf("failed to read standard input: %w", err)
		}
		localPath = staged.Name()
	}
	info, err := os.Stat(localPath)
	if err != nil {
		return fmt.Errorf("cannot upload %s: %w", args[0], err)
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("cannot upload %s: not a regular file", args[0])
	}
	c, err := newClient(cmd)
	if err != nil {
		return err
	}
	stackName := getStackName(cmd)
	existing, createsDir, err := stackFileEntry(c, serverID, stackName, filePath)
	if err != nil {
		return err
	}
	if createsDir {
		fmt.Printf("Creates the directory %s.\n", path.Dir(filePath))
	}
	if existing == nil {
		fmt.Printf("Creates %s (%d bytes).\n", filePath, info.Size())
	} else {
		fmt.Printf("Replaces %s (%d bytes) with %d bytes.\n", filePath, existing.Size, info.Size())
	}
	if !skipConfirm && !confirmApply() {
		fmt.Println("Cancelled.")
		return nil
	}
	if info.Size() == 0 {
		if err := writeStackFile(c, serverID, stackName, filePath, "", "utf-8"); err != nil {
			return err
		}
	} else {
		file, err := os.Open(localPath)
		if err != nil {
			return fmt.Errorf("cannot upload %s: %w", args[0], err)
		}
		resp, _, err := c.API.FilesAPI.ApiV1ServersServeridStacksStacknameFilesUploadPost(c.Ctx, serverID, stackName).File(file).FilePath(filePath).Execute()
		if err != nil {
			return fmt.Errorf("failed to upload %s: %w", filePath, err)
		}
		if !resp.Success {
			return fmt.Errorf("failed to upload %s: API returned success=false", filePath)
		}
	}
	fmt.Printf("Uploaded %s (%d bytes).\n", filePath, info.Size())
	return nil
}

func stackFilePath(filePath string) (string, error) {
	name := path.Base(filePath)
	if filePath == "" || name == "." || name == "/" || name == ".." {
		return "", fmt.Errorf("path must name a file")
	}
	return filePath, nil
}

func stackFileEntry(c *client.Client, serverID int32, stackName, filePath string) (*berth.FileEntry, bool, error) {
	parent := func(p string) string {
		if dir := path.Dir(p); dir != "." && dir != "/" {
			return dir
		}
		return ""
	}
	dir := parent(filePath)
	listing, err := listStackDirectory(c, serverID, stackName, dir)
	if err == nil {
		for _, entry := range listing.Entries {
			if entry.Name == path.Base(filePath) {
				if entry.IsDirectory {
					return nil, false, fmt.Errorf("%s is a directory", filePath)
				}
				return &entry, false, nil
			}
		}
		return nil, false, nil
	}
	for missing := dir; missing != ""; missing = parent(missing) {
		ancestor, ancestorErr := listStackDirectory(c, serverID, stackName, parent(missing))
		if ancestorErr != nil {
			continue
		}
		for _, entry := range ancestor.Entries {
			if entry.Name == path.Base(missing) {
				if entry.IsDirectory {
					return nil, false, err
				}
				return nil, false, fmt.Errorf("%s is a file, not a directory", missing)
			}
		}
		return nil, true, nil
	}
	return nil, false, err
}

func writeStackFile(c *client.Client, serverID int32, stackName, filePath, content, encoding string) error {
	request := berth.NewWriteFileRequest(content, filePath)
	request.SetEncoding(encoding)
	resp, _, err := c.API.FilesAPI.ApiV1ServersServeridStacksStacknameFilesWritePost(c.Ctx, serverID, stackName).WriteFileRequest(*request).Execute()
	if err != nil {
		return fmt.Errorf("failed to write %s: %w", filePath, err)
	}
	if !resp.Success {
		return fmt.Errorf("failed to write %s: API returned success=false", filePath)
	}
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
