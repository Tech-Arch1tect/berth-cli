package cmd

import (
	"fmt"
	"slices"
	"time"

	"github.com/spf13/cobra"
	berth "github.com/tech-arch1tect/berth-go-api-client"
)

var filesArchiveCmd = &cobra.Command{
	Use:   "archive <path>",
	Short: "Pack stack files into an archive inside the stack",
	Long: `Pack files of the stack into a new archive inside the stack, relative to the
stack directory. format is zip, tar or tar.gz; compression (gzip or none)
applies to tar only. include names paths to pack, the whole stack when
omitted; exclude takes glob patterns matched against paths relative to the
stack directory. An existing output is refused rather than replaced. Symlinks
and other special files are left out. follow and timeout work as for Docker
operations.`,
	Args:        cobra.ExactArgs(1),
	RunE:        runFilesArchive,
	Annotations: mcpMetadata("write", "path|Archive to create, relative to the stack directory; must not exist"),
}

var filesExtractCmd = &cobra.Command{
	Use:   "extract <archive>",
	Short: "Unpack an archive inside the stack",
	Long: `Unpack a zip, tar or tar.gz archive that lies inside the stack into a
destination directory inside the stack, the stack directory when omitted.
Existing files are skipped unless overwrite is set. A destination that does
not exist is refused unless create-dirs is set. Entries that would land outside
the destination, symlinks and other special entries are skipped.

Without yes the result states what would change and changes nothing. follow
and timeout work as for Docker operations.`,
	Args:        cobra.ExactArgs(1),
	RunE:        runFilesExtract,
	Annotations: mcpMetadata("confirm-write", "archive|Archive file inside the stack, relative to the stack directory"),
}

func init() {
	filesCmd.AddCommand(filesArchiveCmd, filesExtractCmd)
	for _, command := range []*cobra.Command{filesArchiveCmd, filesExtractCmd} {
		command.Flags().Bool("follow", true, "Wait for the operation and return its output")
		command.Flags().Duration("timeout", time.Hour, "Maximum time to follow the operation")
	}
	filesArchiveCmd.Flags().String("format", "zip", "zip, tar or tar.gz")
	filesArchiveCmd.Flags().String("compression", "", "gzip or none, for tar only")
	filesArchiveCmd.Flags().StringArray("include", nil, "Path to pack, relative to the stack directory (repeat for several); omit for the whole stack")
	filesArchiveCmd.Flags().StringArray("exclude", nil, "Glob pattern to leave out, matched against paths relative to the stack directory (repeat for several)")
	filesExtractCmd.Flags().String("destination", "", "Directory to unpack into, relative to the stack directory; omit for the stack directory")
	filesExtractCmd.Flags().Bool("overwrite", false, "Replace existing files instead of skipping them")
	filesExtractCmd.Flags().Bool("create-dirs", false, "Create the destination when it does not exist")
	addYesFlag(filesExtractCmd)
}

func runFilesArchive(cmd *cobra.Command, args []string) error {
	output := args[0]
	format, _ := cmd.Flags().GetString("format")
	compression, _ := cmd.Flags().GetString("compression")
	includes, _ := cmd.Flags().GetStringArray("include")
	excludes, _ := cmd.Flags().GetStringArray("exclude")
	if !slices.Contains([]string{"zip", "tar", "tar.gz"}, format) {
		return fmt.Errorf("invalid format %q (valid: zip, tar, tar.gz)", format)
	}
	if compression != "" && (format != "tar" || !slices.Contains([]string{"gzip", "none"}, compression)) {
		return fmt.Errorf("compression must be gzip or none, and applies to the tar format only")
	}
	if err := refuseStackRoot(output, "an archive"); err != nil {
		return err
	}
	a, err := newFilesAction(cmd)
	if err != nil {
		return err
	}
	if err := a.free(output); err != nil {
		return err
	}
	options := []string{"--format", format, "--output", output}
	if compression == "" && format == "tar" {
		compression = "none"
	}
	if compression != "" {
		options = append(options, "--compression", compression)
	}
	for _, include := range includes {
		if _, err := a.existing(include); err != nil {
			return err
		}
		options = append(options, "--include", include)
	}
	for _, exclude := range excludes {
		options = append(options, "--exclude", exclude)
	}
	return runStackOperation(cmd, a.server, a.stack, berth.OperationRequest{Command: "create-archive", Options: options, Services: []string{}})
}

func runFilesExtract(cmd *cobra.Command, args []string) error {
	archive := args[0]
	destination, _ := cmd.Flags().GetString("destination")
	overwrite, _ := cmd.Flags().GetBool("overwrite")
	createDirs, _ := cmd.Flags().GetBool("create-dirs")
	a, err := newFilesAction(cmd)
	if err != nil {
		return err
	}
	entry, err := a.existing(archive)
	if err != nil {
		return err
	}
	if entry.IsDirectory {
		return fmt.Errorf("%s is a directory, not an archive", archive)
	}
	target := "the stack directory"
	options := []string{"--archive", archive}
	if !isStackRoot(destination) {
		target = destination
		options = append(options, "--destination", destination)
		destEntry, err := stackPathEntry(a.client, a.server, a.stack, destination)
		switch {
		case err != nil:
			return err
		case destEntry == nil && !createDirs:
			return fmt.Errorf("%s does not exist; set create-dirs to create it", destination)
		case destEntry == nil:
			target += " (created)"
		case !destEntry.IsDirectory:
			return fmt.Errorf("%s is a file, not a directory", destination)
		}
	}
	if overwrite {
		options = append(options, "--overwrite")
	}
	if createDirs {
		options = append(options, "--create-dirs")
	}
	fmt.Printf("Unpacks %s (%d bytes) into %s.\n", archive, entry.Size, target)
	if overwrite {
		fmt.Println("Existing files with the same paths are replaced.")
	} else {
		fmt.Println("Existing files with the same paths are kept and skipped.")
	}
	if !a.proceed() {
		return nil
	}
	return runStackOperation(cmd, a.server, a.stack, berth.OperationRequest{Command: "extract-archive", Options: options, Services: []string{}})
}
