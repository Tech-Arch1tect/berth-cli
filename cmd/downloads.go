package cmd

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/spf13/cobra"
)

var filesDownloadCmd = &cobra.Command{
	Use:   "download <path> <local-path>",
	Short: "Download a stack file to this computer",
	Long: `Download one file of the stack, relative to the stack directory, and save it
on the computer running this command. An existing local file is refused unless
overwrite is set; the saved file replaces it, and a symlink at that path is
replaced rather than followed.`,
	Args:        cobra.ExactArgs(2),
	RunE:        runFilesDownload,
	Annotations: mcpMetadata("local-download", "path|File to download, relative to the stack directory", "local-path|Where to save the file on this computer"),
}

var backupsDownloadCmd = &cobra.Command{
	Use:   "download <backup-id> <local-path>",
	Short: "Download a file or directory from a backup to this computer",
	Long: `Download one file or directory from a backup component and save it on the
computer running this command: a file as it is, a directory as a tar.gz
archive. An existing local file is refused unless overwrite is set. Reading
backup contents needs both backup and file read access to the stack.`,
	Args:        cobra.ExactArgs(2),
	RunE:        runBackupsDownload,
	Annotations: mcpMetadata("local-download", backupIDPositional, "local-path|Where to save the download on this computer"),
}

func init() {
	filesCmd.AddCommand(filesDownloadCmd)
	backupsCmd.AddCommand(backupsDownloadCmd)
	addServerIDFlag(backupsDownloadCmd, false)
	addStackFlag(backupsDownloadCmd, false)
	backupsDownloadCmd.Flags().String("component", "", "Backup component ID, as listed by show")
	backupsDownloadCmd.Flags().String("path", "", "File or directory inside the component")
	backupsDownloadCmd.MarkFlagRequired("component")
	backupsDownloadCmd.MarkFlagRequired("path")
	for _, command := range []*cobra.Command{filesDownloadCmd, backupsDownloadCmd} {
		command.Flags().Bool("overwrite", false, "Replace an existing local file")
	}
}

func saveDownload(localPath string, overwrite bool, body io.Reader) (int64, error) {
	if !overwrite {
		file, err := os.OpenFile(localPath, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
		if errors.Is(err, os.ErrExist) {
			return 0, fmt.Errorf("%s already exists; set overwrite to replace it", localPath)
		}
		if err != nil {
			return 0, err
		}
		written, err := io.Copy(file, body)
		if closeErr := file.Close(); err == nil {
			err = closeErr
		}
		if err != nil {
			os.Remove(localPath)
			return 0, err
		}
		return written, nil
	}
	if info, err := os.Lstat(localPath); err == nil && info.IsDir() {
		return 0, fmt.Errorf("%s is a directory", localPath)
	}
	temporary, err := os.CreateTemp(filepath.Dir(localPath), "."+filepath.Base(localPath)+".*")
	if err != nil {
		return 0, err
	}
	written, err := io.Copy(temporary, body)
	if closeErr := temporary.Close(); err == nil {
		err = closeErr
	}
	if err == nil {
		err = os.Chmod(temporary.Name(), 0o644)
	}
	if err == nil {
		err = os.Rename(temporary.Name(), localPath)
	}
	if err != nil {
		os.Remove(temporary.Name())
		return 0, err
	}
	return written, nil
}

func finishDownload(body *os.File, localPath string, cmd *cobra.Command, source string) error {
	defer os.Remove(body.Name())
	defer body.Close()
	overwrite, _ := cmd.Flags().GetBool("overwrite")
	written, err := saveDownload(localPath, overwrite, body)
	if err != nil {
		return fmt.Errorf("failed to save %s: %w", source, err)
	}
	fmt.Printf("Saved %s to %s (%d bytes).\n", source, localPath, written)
	return nil
}

func runFilesDownload(cmd *cobra.Command, args []string) error {
	a, err := newFilesAction(cmd)
	if err != nil {
		return err
	}
	body, _, err := a.client.API.FilesAPI.ApiV1ServersServeridStacksStacknameFilesDownloadGet(a.client.Ctx, a.server, a.stack).FilePath(args[0]).Execute()
	if err != nil {
		return fmt.Errorf("failed to download %s: %w", args[0], err)
	}
	return finishDownload(body, args[1], cmd, args[0])
}

func runBackupsDownload(cmd *cobra.Command, args []string) error {
	serverID, err := getServerID(cmd)
	if err != nil {
		return err
	}
	stackName := getStackName(cmd)
	component, _ := cmd.Flags().GetString("component")
	source, _ := cmd.Flags().GetString("path")
	if stackName == "" || args[0] == "" || component == "" || source == "" {
		return fmt.Errorf("stack name, backup ID, component and path must not be empty")
	}
	c, err := newClient(cmd)
	if err != nil {
		return err
	}
	body, _, err := c.API.BackupsAPI.ApiV1ServersServeridStacksStacknameBackupsBackupidDownloadGet(c.Ctx, serverID, stackName, args[0]).Component(component).Path(source).Execute()
	if err != nil {
		return fmt.Errorf("failed to download %s from backup %s: %w", source, args[0], err)
	}
	return finishDownload(body, args[1], cmd, source)
}
