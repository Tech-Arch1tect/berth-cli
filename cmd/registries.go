package cmd

import (
	"fmt"
	"os"
	"strconv"

	"github.com/Tech-Arch1tect/berth-cli/pkg/client"
	"github.com/Tech-Arch1tect/berth-cli/pkg/output"
	"github.com/spf13/cobra"
	berth "github.com/tech-arch1tect/berth-go-api-client"
)

var registriesCmd = &cobra.Command{
	Use:         "registries",
	Short:       "Read and remove registry credentials of a server",
	Annotations: mcpTransportMetadata(),
}

var registriesListCmd = &cobra.Command{
	Use:   "list",
	Short: "List a server's registry credentials",
	Long: `List the registry credentials stored for a server: ID, registry URL, username,
and the stack and image patterns each applies to. Passwords are never returned.
Needs the registries.manage permission.`,
	Args:        cobra.NoArgs,
	RunE:        runRegistriesList,
	Annotations: mcpMetadata("read"),
}

var registriesShowCmd = &cobra.Command{
	Use:         "show <id>",
	Short:       "Show one registry credential",
	Long:        `Show one registry credential of a server: registry URL, username, stack and image patterns, and when it was created and last updated. The password is never returned. Needs the registries.manage permission.`,
	Args:        cobra.ExactArgs(1),
	RunE:        runRegistriesShow,
	Annotations: mcpMetadata("read", registryIDPositional),
}

var registriesDeleteCmd = &cobra.Command{
	Use:   "delete <id>",
	Short: "Delete a registry credential",
	Long: `Delete one registry credential of a server. Image pulls for the stacks it
covered no longer authenticate to that registry. Needs the registries.manage
permission.

Without yes the result describes the credential that would be deleted and
changes nothing.`,
	Args:        cobra.ExactArgs(1),
	RunE:        runRegistriesDelete,
	Annotations: mcpMetadata("confirm-write", registryIDPositional),
}

const registryIDPositional = "id|Registry credential ID from the registries list"

func init() {
	rootCmd.AddCommand(registriesCmd)
	registriesCmd.AddCommand(registriesListCmd, registriesShowCmd, registriesDeleteCmd)
	for _, command := range []*cobra.Command{registriesListCmd, registriesShowCmd, registriesDeleteCmd} {
		addServerIDFlag(command, false)
	}
	addYesFlag(registriesDeleteCmd)
}

func registryRow(credential berth.RegistryCredentialInfo) map[string]any {
	return map[string]any{
		"id":            credential.Id,
		"registry_url":  credential.RegistryUrl,
		"username":      credential.Username,
		"stack_pattern": credential.StackPattern,
		"image_pattern": credential.GetImagePattern(),
		"created_at":    credential.CreatedAt,
		"updated_at":    credential.UpdatedAt,
	}
}

func printRegistries(credentials []berth.RegistryCredentialInfo) error {
	format, err := getOutputFormat()
	if err != nil {
		return err
	}
	table := &output.TableData{
		Columns: []output.Column{
			{Header: "ID", Field: "id"}, {Header: "Registry", Field: "registry_url"}, {Header: "Username", Field: "username"},
			{Header: "Stacks", Field: "stack_pattern"}, {Header: "Images", Field: "image_pattern"}, {Header: "Updated", Field: "updated_at"},
		},
		Rows: []map[string]any{},
	}
	for _, credential := range credentials {
		table.Rows = append(table.Rows, registryRow(credential))
	}
	return output.NewWithColour(format, output.ColourSupported(flagNoColour)).Print(os.Stdout, table)
}

func registryTarget(cmd *cobra.Command, args []string) (*client.Client, int32, int32, error) {
	serverID, err := getServerID(cmd)
	if err != nil {
		return nil, 0, 0, err
	}
	var id int32
	if len(args) > 0 {
		parsed, err := strconv.ParseInt(args[0], 10, 32)
		if err != nil || parsed <= 0 {
			return nil, 0, 0, fmt.Errorf("invalid registry credential ID %q", args[0])
		}
		id = int32(parsed)
	}
	c, err := newClient(cmd)
	if err != nil {
		return nil, 0, 0, err
	}
	return c, serverID, id, nil
}

func readRegistry(c *client.Client, serverID, id int32) (berth.RegistryCredentialInfo, error) {
	resp, _, err := c.API.RegistriesAPI.ApiV1ServersServeridRegistriesIdGet(c.Ctx, serverID, id).Execute()
	if err != nil {
		return berth.RegistryCredentialInfo{}, fmt.Errorf("failed to read registry credential %d: %w", id, err)
	}
	return resp.Data.Credential, nil
}

func runRegistriesList(cmd *cobra.Command, args []string) error {
	c, serverID, _, err := registryTarget(cmd, args)
	if err != nil {
		return err
	}
	resp, _, err := c.API.RegistriesAPI.ApiV1ServersServeridRegistriesGet(c.Ctx, serverID).Execute()
	if err != nil {
		return fmt.Errorf("failed to list registry credentials: %w", err)
	}
	return printRegistries(resp.Data.Credentials)
}

func runRegistriesShow(cmd *cobra.Command, args []string) error {
	c, serverID, id, err := registryTarget(cmd, args)
	if err != nil {
		return err
	}
	credential, err := readRegistry(c, serverID, id)
	if err != nil {
		return err
	}
	format, err := getOutputFormat()
	if err != nil {
		return err
	}
	if format == output.FormatJSON {
		return output.NewWithColour(format, false).Print(os.Stdout, registryRow(credential))
	}
	return printRegistries([]berth.RegistryCredentialInfo{credential})
}

func runRegistriesDelete(cmd *cobra.Command, args []string) error {
	c, serverID, id, err := registryTarget(cmd, args)
	if err != nil {
		return err
	}
	credential, err := readRegistry(c, serverID, id)
	if err != nil {
		return err
	}
	images := credential.GetImagePattern()
	if images == "" {
		images = "any image"
	}
	fmt.Printf("Deletes registry credential %d of server %d: %s as %s, for stacks %s and %s.\n", id, serverID, credential.RegistryUrl, credential.Username, credential.StackPattern, images)
	if skipConfirm, _ := cmd.Flags().GetBool("yes"); !skipConfirm && !confirmApply() {
		fmt.Println("Cancelled.")
		return nil
	}
	if _, _, err := c.API.RegistriesAPI.ApiV1ServersServeridRegistriesIdDelete(c.Ctx, serverID, id).Execute(); err != nil {
		return fmt.Errorf("failed to delete registry credential %d: %w", id, err)
	}
	fmt.Printf("Deleted registry credential %d.\n", id)
	return nil
}
