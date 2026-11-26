package cmd

import (
	"encoding/json"
	"fmt"

	"github.com/spf13/cobra"
	berth "github.com/tech-arch1tect/berth-go-api-client"
)

var composeAddNetworkCmd = &cobra.Command{
	Use:   "add-network <service> <network-name>",
	Short: "Add a service to a network",
	Long: `Add a service to a network in a Docker Compose stack.

The network must already exist at the stack level.

Examples:
  # Add service to a network
  berth-cli compose add-network -s 1 -n my-stack nginx frontend

  # Skip confirmation
  berth-cli compose add-network -s 1 -n my-stack nginx backend --yes`,
	Args:        cobra.ExactArgs(2),
	RunE:        runComposeAddNetwork,
	Annotations: mcpMetadata("confirm-write", "service", "network-name"),
}

var composeRemoveNetworkCmd = &cobra.Command{
	Use:   "remove-network <service> <network-name>",
	Short: "Remove a service from a network",
	Long: `Remove a service from a network in a Docker Compose stack.

Examples:
  # Remove service from a network
  berth-cli compose remove-network -s 1 -n my-stack nginx frontend

  # Skip confirmation
  berth-cli compose remove-network -s 1 -n my-stack nginx frontend --yes`,
	Args:        cobra.ExactArgs(2),
	RunE:        runComposeRemoveNetwork,
	Annotations: mcpMetadata("confirm-write", "service", "network-name"),
}

func init() {
	composeCmd.AddCommand(composeAddNetworkCmd)
	composeCmd.AddCommand(composeRemoveNetworkCmd)
	addYesFlag(composeAddNetworkCmd)
	addYesFlag(composeRemoveNetworkCmd)
}

func getServiceNetworks(services map[string]map[string]any, serviceName string) (map[string]*berth.ServiceNetworkConfig, error) {
	service, ok := services[serviceName]
	if !ok {
		return nil, serviceNotFoundError(services, serviceName)
	}
	result := make(map[string]*berth.ServiceNetworkConfig)
	networksRaw, ok := service["networks"]
	if !ok || networksRaw == nil {
		return result, nil
	}
	networks, ok := networksRaw.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("invalid networks format")
	}
	for name, cfg := range networks {
		network := berth.NewServiceNetworkConfig()
		if cfg != nil {
			encoded, err := json.Marshal(cfg)
			if err != nil {
				return nil, fmt.Errorf("invalid network %q: %w", name, err)
			}
			if err := json.Unmarshal(encoded, network); err != nil {
				return nil, fmt.Errorf("invalid network %q: %w", name, err)
			}
		}
		result[name] = network
	}
	return result, nil
}

func runComposeAddNetwork(cmd *cobra.Command, args []string) error {
	c, err := newClient(cmd)
	if err != nil {
		return err
	}

	serverID, err := getServerID(cmd)
	if err != nil {
		return err
	}

	stackName := getStackName(cmd)
	serviceName := args[0]
	networkName := args[1]
	skipConfirm, _ := cmd.Flags().GetBool("yes")

	resp, _, err := c.API.ComposeAPI.ApiV1ServersServeridStacksStacknameComposeGet(c.Ctx, serverID, stackName).Execute()
	if err != nil {
		return fmt.Errorf("failed to get compose config: %w", err)
	}

	data := resp.GetData()

	stackNetworks := data.GetNetworks()
	if _, exists := stackNetworks[networkName]; !exists {
		return fmt.Errorf("network '%s' does not exist in stack. Define it first with 'compose create-network'", networkName)
	}

	currentNetworks, err := getServiceNetworks(data.GetServices(), serviceName)
	if err != nil {
		return err
	}

	if _, exists := currentNetworks[networkName]; exists {
		return fmt.Errorf("service '%s' is already in network '%s'", serviceName, networkName)
	}

	currentNetworks[networkName] = berth.NewServiceNetworkConfig()

	changes := berth.NewServiceChanges()
	changes.SetNetworks(currentNetworks)
	if err := updateComposeWithConfirm(c, serverID, stackName, serviceChanges(serviceName, *changes), skipConfirm); err != nil {
		return err
	}

	fmt.Printf("Successfully added service '%s' to network '%s'\n", serviceName, networkName)
	return nil
}

func runComposeRemoveNetwork(cmd *cobra.Command, args []string) error {
	c, err := newClient(cmd)
	if err != nil {
		return err
	}

	serverID, err := getServerID(cmd)
	if err != nil {
		return err
	}

	stackName := getStackName(cmd)
	serviceName := args[0]
	networkName := args[1]
	skipConfirm, _ := cmd.Flags().GetBool("yes")

	resp, _, err := c.API.ComposeAPI.ApiV1ServersServeridStacksStacknameComposeGet(c.Ctx, serverID, stackName).Execute()
	if err != nil {
		return fmt.Errorf("failed to get compose config: %w", err)
	}

	data := resp.GetData()

	currentNetworks, err := getServiceNetworks(data.GetServices(), serviceName)
	if err != nil {
		return err
	}

	if _, exists := currentNetworks[networkName]; !exists {
		return fmt.Errorf("service '%s' is not in network '%s'", serviceName, networkName)
	}

	if len(currentNetworks) == 1 && networkName == "default" {
		return fmt.Errorf("cannot remove service from 'default' network when it's the only network.\nDocker Compose requires services to be on at least one network")
	}

	if len(currentNetworks) == 1 {
		fmt.Printf("Warning: Removing the last network from service '%s'.\n", serviceName)
		fmt.Println("Docker Compose will automatically add the service to the default network.")
	}

	delete(currentNetworks, networkName)

	changes := berth.NewServiceChanges()
	changes.SetNetworks(currentNetworks)
	if err := updateComposeWithConfirm(c, serverID, stackName, serviceChanges(serviceName, *changes), skipConfirm); err != nil {
		return err
	}

	fmt.Printf("Successfully removed service '%s' from network '%s'\n", serviceName, networkName)
	return nil
}
