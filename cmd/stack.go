package cmd

import (
	"fmt"
	"net/http"
	"os"
	"sort"
	"strings"

	"github.com/Tech-Arch1tect/berth-cli/pkg/client"
	"github.com/Tech-Arch1tect/berth-cli/pkg/output"
	"github.com/spf13/cobra"
	berth "github.com/tech-arch1tect/berth-go-api-client"
)

var stackCmd = &cobra.Command{
	Use:         "stack",
	Short:       "Read a stack's Docker resources and your permissions on it",
	Annotations: mcpTransportMetadata(),
}

var stackImagesCmd = &cobra.Command{
	Use:   "images",
	Short: "Show the images used by a stack's containers",
	Long: `Show the image behind each of a stack's containers: image name and ID, tags
and digests, architecture, size, configuration (environment, command,
entrypoint, working directory) and layer history. Only containers that exist
are listed, so a stack that has never been started has none.`,
	Args:        cobra.NoArgs,
	RunE:        runStackImages,
	Annotations: mcpMetadata("read"),
}

var stackNetworksCmd = &cobra.Command{
	Use:   "networks",
	Short: "Show a stack's networks",
	Long: `Show the networks a stack defines or uses: name, driver, whether it exists and
whether it is external, IP address management (subnets and gateways), labels,
options and the containers attached with their addresses.`,
	Args:        cobra.NoArgs,
	RunE:        runStackNetworks,
	Annotations: mcpMetadata("read"),
}

var stackVolumesCmd = &cobra.Command{
	Use:   "volumes",
	Short: "Show a stack's volumes",
	Long: `Show the volumes a stack defines or mounts: name, driver, whether it exists and
whether it is external, mount point, labels, and which services and
containers mount it at which paths.`,
	Args:        cobra.NoArgs,
	RunE:        runStackVolumes,
	Annotations: mcpMetadata("read"),
}

var stackPermissionsCmd = &cobra.Command{
	Use:   "permissions",
	Short: "Show your permissions on a stack",
	Long: `Show the permissions the current credentials hold on a stack, for example
stacks.manage, files.write or backups.restore. Use it to check whether an
action is allowed before attempting it.`,
	Args:        cobra.NoArgs,
	RunE:        runStackPermissions,
	Annotations: mcpMetadata("read"),
}

var stackEnvCmd = &cobra.Command{
	Use:   "env [service]",
	Short: "Show a stack's environment variables",
	Long: `Show the environment variables of a stack's services, or of one service: key,
value, where it comes from (the compose configuration or the running
container) and whether it is sensitive. Variables whose names look like
secrets (for example containing PASSWORD or TOKEN) are sensitive, and their
values are returned as *** unless unmask is set. Unmasking needs the
stacks.manage permission and is recorded in the security audit log as
stack secrets viewed.`,
	Args:        cobra.RangeArgs(0, 1),
	RunE:        runStackEnv,
	Annotations: mcpMetadata("read", "service?"),
}

var stackCreateCmd = &cobra.Command{
	Use:   "create <name>",
	Short: "Create a stack",
	Long: `Create a stack on a server: a new stack directory holding a starter
docker-compose.yml. Nothing else is created and nothing starts. The name must
be free on the server and allowed by your stacks.create permission. Stacks
cannot be deleted through Berth, so check the name first. Next, define
services with the compose tools and start the stack with berth_docker_up.`,
	Args:        cobra.ExactArgs(1),
	RunE:        runStackCreate,
	Annotations: mcpMetadata("confirm-write", "name|Name of the new stack: the directory name on the server"),
}

func init() {
	rootCmd.AddCommand(stackCmd)
	for _, command := range []*cobra.Command{stackImagesCmd, stackNetworksCmd, stackVolumesCmd, stackPermissionsCmd, stackEnvCmd} {
		stackCmd.AddCommand(command)
		addServerIDFlag(command, false)
		addStackFlag(command, false)
	}
	stackEnvCmd.Flags().Bool("unmask", false, "Return the real values of sensitive variables (needs stacks.manage; audited)")
	stackCmd.AddCommand(stackCreateCmd)
	addServerIDFlag(stackCreateCmd, false)
	addYesFlag(stackCreateCmd)
}

type stackRequest struct {
	client  *client.Client
	server  int32
	stack   string
	printer output.Printer
	json    bool
}

func newStackRequest(cmd *cobra.Command) (*stackRequest, error) {
	serverID, err := getServerID(cmd)
	if err != nil {
		return nil, err
	}
	stackName := getStackName(cmd)
	if stackName == "" {
		return nil, fmt.Errorf("stack name must not be empty")
	}
	format, err := getOutputFormat()
	if err != nil {
		return nil, err
	}
	c, err := newClient(cmd)
	if err != nil {
		return nil, err
	}
	return &stackRequest{
		client: c, server: serverID, stack: stackName,
		printer: output.NewWithColour(format, output.ColourSupported(flagNoColour)), json: format == output.FormatJSON,
	}, nil
}

func runStackImages(cmd *cobra.Command, _ []string) error {
	r, err := newStackRequest(cmd)
	if err != nil {
		return err
	}
	resp, _, err := r.client.API.StacksAPI.ApiV1ServersServeridStacksStacknameImagesGet(r.client.Ctx, r.server, r.stack).Execute()
	if err != nil {
		return fmt.Errorf("failed to read stack images: %w", err)
	}
	if !resp.Success {
		return fmt.Errorf("failed to read stack images: API returned success=false")
	}
	images := resp.Data.Images
	if images == nil {
		images = []berth.ContainerImageDetails{}
	}
	if r.json {
		return r.printer.Print(os.Stdout, map[string]any{"images": images})
	}
	if len(images) == 0 {
		return r.printer.PrintEmpty(os.Stdout, "No containers, so no images.")
	}
	table := &output.TableData{Columns: []output.Column{
		{Header: "Container", Field: "container"},
		{Header: "Image", Field: "image"},
		{Header: "Image ID", Field: "id"},
		{Header: "Architecture", Field: "arch"},
		{Header: "Size (bytes)", Field: "size"},
	}}
	for _, image := range images {
		table.Rows = append(table.Rows, map[string]any{
			"container": image.ContainerName, "image": image.ImageName, "id": image.ImageId,
			"arch": image.ImageInfo.Os + "/" + image.ImageInfo.Architecture, "size": image.ImageInfo.Size,
		})
	}
	return r.printer.Print(os.Stdout, table)
}

func runStackNetworks(cmd *cobra.Command, _ []string) error {
	r, err := newStackRequest(cmd)
	if err != nil {
		return err
	}
	resp, _, err := r.client.API.StacksAPI.ApiV1ServersServeridStacksStacknameNetworksGet(r.client.Ctx, r.server, r.stack).Execute()
	if err != nil {
		return fmt.Errorf("failed to read stack networks: %w", err)
	}
	if !resp.Success {
		return fmt.Errorf("failed to read stack networks: API returned success=false")
	}
	networks := resp.Data.Networks
	if networks == nil {
		networks = []berth.Network{}
	}
	if r.json {
		return r.printer.Print(os.Stdout, map[string]any{"networks": networks})
	}
	if len(networks) == 0 {
		return r.printer.PrintEmpty(os.Stdout, "No networks.")
	}
	table := &output.TableData{Columns: []output.Column{
		{Header: "Name", Field: "name"},
		{Header: "Driver", Field: "driver"},
		{Header: "Exists", Field: "exists", Colour: output.BoolColour},
		{Header: "Subnets", Field: "subnets"},
		{Header: "Containers", Field: "containers"},
	}}
	for _, network := range networks {
		var subnets, containers []string
		if ipam := network.Ipam.Get(); ipam != nil {
			for _, config := range ipam.Config {
				subnets = append(subnets, config.GetSubnet())
			}
		}
		for _, endpoint := range network.GetContainers() {
			containers = append(containers, endpoint.Name)
		}
		sort.Strings(containers)
		table.Rows = append(table.Rows, map[string]any{
			"name": network.Name, "driver": network.GetDriver(), "exists": network.Exists,
			"subnets": strings.Join(subnets, ","), "containers": strings.Join(containers, ","),
		})
	}
	return r.printer.Print(os.Stdout, table)
}

func runStackVolumes(cmd *cobra.Command, _ []string) error {
	r, err := newStackRequest(cmd)
	if err != nil {
		return err
	}
	resp, _, err := r.client.API.StacksAPI.ApiV1ServersServeridStacksStacknameVolumesGet(r.client.Ctx, r.server, r.stack).Execute()
	if err != nil {
		return fmt.Errorf("failed to read stack volumes: %w", err)
	}
	if !resp.Success {
		return fmt.Errorf("failed to read stack volumes: API returned success=false")
	}
	volumes := resp.Data.Volumes
	if volumes == nil {
		volumes = []berth.Volume{}
	}
	if r.json {
		return r.printer.Print(os.Stdout, map[string]any{"volumes": volumes})
	}
	if len(volumes) == 0 {
		return r.printer.PrintEmpty(os.Stdout, "No volumes.")
	}
	table := &output.TableData{Columns: []output.Column{
		{Header: "Name", Field: "name"},
		{Header: "Driver", Field: "driver"},
		{Header: "Exists", Field: "exists", Colour: output.BoolColour},
		{Header: "Used By", Field: "used_by"},
	}}
	for _, volume := range volumes {
		var users []string
		for _, usage := range volume.UsedBy {
			for _, mount := range usage.Mounts {
				users = append(users, usage.ServiceName+":"+mount.Target)
			}
		}
		table.Rows = append(table.Rows, map[string]any{
			"name": volume.Name, "driver": volume.GetDriver(), "exists": volume.Exists, "used_by": strings.Join(users, ","),
		})
	}
	return r.printer.Print(os.Stdout, table)
}

func runStackPermissions(cmd *cobra.Command, _ []string) error {
	r, err := newStackRequest(cmd)
	if err != nil {
		return err
	}
	resp, _, err := r.client.API.StacksAPI.ApiV1ServersServeridStacksStacknamePermissionsGet(r.client.Ctx, r.server, r.stack).Execute()
	if err != nil {
		return fmt.Errorf("failed to read stack permissions: %w", err)
	}
	if !resp.Success {
		return fmt.Errorf("failed to read stack permissions: API returned success=false")
	}
	permissions := resp.Data.Permissions
	if permissions == nil {
		permissions = []string{}
	}
	if r.json {
		return r.printer.Print(os.Stdout, map[string]any{"permissions": permissions})
	}
	if len(permissions) == 0 {
		return r.printer.PrintEmpty(os.Stdout, "No permissions on this stack.")
	}
	_, err = fmt.Fprintln(os.Stdout, strings.Join(permissions, "\n"))
	return err
}

func runStackEnv(cmd *cobra.Command, args []string) error {
	r, err := newStackRequest(cmd)
	if err != nil {
		return err
	}
	unmask, _ := cmd.Flags().GetBool("unmask")
	request := r.client.API.StacksAPI.ApiV1ServersServeridStacksStacknameEnvironmentGet(r.client.Ctx, r.server, r.stack)
	if unmask {
		request = request.Unmask("true")
	}
	resp, _, err := request.Execute()
	if err != nil {
		return fmt.Errorf("failed to read stack environment: %w", err)
	}
	if !resp.Success {
		return fmt.Errorf("failed to read stack environment: API returned success=false")
	}
	services := resp.Data.Services
	if services == nil {
		services = map[string][]berth.ServiceEnvironment{}
	}
	if len(args) == 1 {
		selected, ok := services[args[0]]
		if !ok {
			return fmt.Errorf("service %q has no environment in stack %q", args[0], r.stack)
		}
		services = map[string][]berth.ServiceEnvironment{args[0]: selected}
	}
	if r.json {
		return r.printer.Print(os.Stdout, map[string]any{"services": services})
	}
	names := make([]string, 0, len(services))
	for name := range services {
		names = append(names, name)
	}
	sort.Strings(names)
	table := &output.TableData{Columns: []output.Column{
		{Header: "Service", Field: "service"},
		{Header: "Key", Field: "key"},
		{Header: "Value", Field: "value"},
		{Header: "Sensitive", Field: "sensitive"},
		{Header: "Source", Field: "source"},
	}}
	for _, name := range names {
		for _, group := range services[name] {
			for _, variable := range group.Variables {
				table.Rows = append(table.Rows, map[string]any{
					"service": name, "key": variable.Key, "value": variable.Value,
					"sensitive": variable.IsSensitive, "source": variable.Source,
				})
			}
		}
	}
	if len(table.Rows) == 0 {
		return r.printer.PrintEmpty(os.Stdout, "No environment variables.")
	}
	return r.printer.Print(os.Stdout, table)
}

func runStackCreate(cmd *cobra.Command, args []string) error {
	serverID, err := getServerID(cmd)
	if err != nil {
		return err
	}
	name := args[0]
	if name == "" {
		return fmt.Errorf("stack name must not be empty")
	}
	skipConfirm, _ := cmd.Flags().GetBool("yes")
	c, err := newClient(cmd)
	if err != nil {
		return err
	}
	allowed, _, err := c.API.StacksAPI.ApiV1ServersServeridStacksCanCreateGet(c.Ctx, serverID).Execute()
	if err != nil {
		return fmt.Errorf("failed to check whether stacks can be created: %w", err)
	}
	if !allowed.Success || !allowed.Data.CanCreate {
		return fmt.Errorf("you may not create stacks on server %d", serverID)
	}
	_, existing, err := c.API.StacksAPI.ApiV1ServersServeridStacksStacknameGet(c.Ctx, serverID, name).Execute()
	switch {
	case err == nil:
		return fmt.Errorf("stack %q already exists on server %d", name, serverID)
	case existing == nil || existing.StatusCode != http.StatusNotFound:
		return fmt.Errorf("failed to check whether stack %q exists: %w", name, err)
	}
	fmt.Printf("Creates stack %s on server %d: a new stack directory with a starter docker-compose.yml.\n", name, serverID)
	if !skipConfirm && !confirmApply() {
		fmt.Println("Cancelled.")
		return nil
	}
	resp, _, err := c.API.StacksAPI.ApiV1ServersServeridStacksPost(c.Ctx, serverID).CreateStackRequest(berth.CreateStackRequest{Name: name}).Execute()
	if err != nil {
		return fmt.Errorf("failed to create stack: %w", err)
	}
	if !resp.Success {
		return fmt.Errorf("failed to create stack: API returned success=false")
	}
	created := resp.Data.Stack.Get()
	if created == nil {
		return fmt.Errorf("failed to create stack: API returned no stack")
	}
	fmt.Printf("Created stack %s at %s with %s.\n", created.Name, created.Path, created.ComposeFile)
	return nil
}
