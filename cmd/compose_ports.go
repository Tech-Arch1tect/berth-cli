package cmd

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/spf13/cobra"
	berth "github.com/tech-arch1tect/berth-go-api-client"
)

var composeAddPortCmd = &cobra.Command{
	Use:   "add-port <service> <port-mapping>",
	Short: "Add a port mapping to a service",
	Long: `Add a port mapping to a service in a Docker Compose stack.

Port format: [host_ip:]published:target[/protocol]

Examples:
  # Add basic port mapping (host:container)
  berth-cli compose add-port -s 1 -n my-stack nginx 8080:80

  # Add port with protocol
  berth-cli compose add-port -s 1 -n my-stack nginx 443:443/tcp

  # Add port with host IP binding
  berth-cli compose add-port -s 1 -n my-stack nginx 127.0.0.1:8080:80

  # Skip confirmation
  berth-cli compose add-port -s 1 -n my-stack nginx 8080:80 --yes`,
	Args:        cobra.ExactArgs(2),
	RunE:        runComposeAddPort,
	Annotations: mcpMetadata("confirm-write", "service", "port-mapping"),
}

var composeRemovePortCmd = &cobra.Command{
	Use:   "remove-port <service> <port-mapping>",
	Short: "Remove a port mapping from a service",
	Long: `Remove a port mapping from a service in a Docker Compose stack.

Port format: [host_ip:]published:target[/protocol]

Examples:
  # Remove port mapping
  berth-cli compose remove-port -s 1 -n my-stack nginx 8080:80

  # Skip confirmation
  berth-cli compose remove-port -s 1 -n my-stack nginx 8080:80 --yes`,
	Args:        cobra.ExactArgs(2),
	RunE:        runComposeRemovePort,
	Annotations: mcpMetadata("confirm-write", "service", "port-mapping"),
}

func init() {
	composeCmd.AddCommand(composeAddPortCmd)
	composeCmd.AddCommand(composeRemovePortCmd)
	addYesFlag(composeAddPortCmd)
	addYesFlag(composeRemovePortCmd)
}

func parsePortMapping(s string) (berth.PortMapping, error) {
	protocol := "tcp"
	if idx := strings.LastIndex(s, "/"); idx != -1 {
		protocol = s[idx+1:]
		s = s[:idx]
	}
	var port berth.PortMapping
	parts := strings.Split(s, ":")
	switch len(parts) {
	case 2:
		port.SetPublished(parts[0])
		port.Target = parts[1]
	case 3:
		port.SetHostIp(parts[0])
		port.SetPublished(parts[1])
		port.Target = parts[2]
	default:
		return port, fmt.Errorf("invalid port format: %s (expected [host_ip:]published:target[/protocol])", s)
	}
	if protocol != "" && protocol != "tcp" {
		port.SetProtocol(protocol)
	}
	return port, nil
}

func portsMatch(a, b berth.PortMapping) bool {
	return a.Target == b.Target && a.GetPublished() == b.GetPublished()
}

func composeString(value any) string {
	switch v := value.(type) {
	case string:
		return v
	case float64:
		return strconv.FormatFloat(v, 'f', -1, 64)
	default:
		return ""
	}
}

func normalizePortEntry(p any) (berth.PortMapping, error) {
	switch v := p.(type) {
	case map[string]any:
		port := berth.PortMapping{Target: composeString(v["target"])}
		if published, ok := v["published"]; ok {
			port.SetPublished(composeString(published))
		}
		if hostIP, ok := v["host_ip"].(string); ok {
			port.SetHostIp(hostIP)
		}
		if protocol, ok := v["protocol"].(string); ok {
			port.SetProtocol(protocol)
		}
		return port, nil
	case string:
		return parsePortMapping(v)
	case float64:
		port := berth.PortMapping{Target: strconv.FormatFloat(v, 'f', -1, 64)}
		port.SetPublished("")
		return port, nil
	default:
		return berth.PortMapping{}, fmt.Errorf("unsupported port format: %T", p)
	}
}

func getCurrentPorts(services map[string]map[string]any, serviceName string) ([]berth.PortMapping, error) {
	service, ok := services[serviceName]
	if !ok {
		return nil, serviceNotFoundError(services, serviceName)
	}
	ports := []berth.PortMapping{}
	portsRaw, ok := service["ports"]
	if !ok || portsRaw == nil {
		return ports, nil
	}
	portsSlice, ok := portsRaw.([]any)
	if !ok {
		return nil, fmt.Errorf("invalid ports format")
	}
	for _, p := range portsSlice {
		port, err := normalizePortEntry(p)
		if err != nil {
			return nil, fmt.Errorf("invalid port entry: %v", err)
		}
		ports = append(ports, port)
	}
	return ports, nil
}

func runComposeAddPort(cmd *cobra.Command, args []string) error {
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
	portStr := args[1]
	skipConfirm, _ := cmd.Flags().GetBool("yes")

	newPort, err := parsePortMapping(portStr)
	if err != nil {
		return err
	}

	resp, _, err := c.API.ComposeAPI.ApiV1ServersServeridStacksStacknameComposeGet(c.Ctx, serverID, stackName).Execute()
	if err != nil {
		return fmt.Errorf("failed to get compose config: %w", err)
	}

	data := resp.GetData()

	currentPorts, err := getCurrentPorts(data.GetServices(), serviceName)
	if err != nil {
		return err
	}

	for _, p := range currentPorts {
		if portsMatch(p, newPort) {
			return fmt.Errorf("port mapping %s already exists", portStr)
		}
	}

	changes := berth.NewServiceChanges()
	changes.SetPorts(append(currentPorts, newPort))
	if err := updateComposeWithConfirm(c, serverID, stackName, serviceChanges(serviceName, *changes), skipConfirm); err != nil {
		return err
	}

	fmt.Printf("Successfully added port %s to service '%s'\n", portStr, serviceName)
	return nil
}

func runComposeRemovePort(cmd *cobra.Command, args []string) error {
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
	portStr := args[1]
	skipConfirm, _ := cmd.Flags().GetBool("yes")

	targetPort, err := parsePortMapping(portStr)
	if err != nil {
		return err
	}

	resp, _, err := c.API.ComposeAPI.ApiV1ServersServeridStacksStacknameComposeGet(c.Ctx, serverID, stackName).Execute()
	if err != nil {
		return fmt.Errorf("failed to get compose config: %w", err)
	}

	data := resp.GetData()

	currentPorts, err := getCurrentPorts(data.GetServices(), serviceName)
	if err != nil {
		return err
	}

	newPorts := []berth.PortMapping{}
	found := false
	for _, p := range currentPorts {
		if portsMatch(p, targetPort) {
			found = true
			continue
		}
		newPorts = append(newPorts, p)
	}

	if !found {
		return fmt.Errorf("port mapping %s not found", portStr)
	}

	changes := berth.NewServiceChanges()
	changes.SetPorts(newPorts)
	if err := updateComposeWithConfirm(c, serverID, stackName, serviceChanges(serviceName, *changes), skipConfirm); err != nil {
		return err
	}

	fmt.Printf("Successfully removed port %s from service '%s'\n", portStr, serviceName)
	return nil
}
