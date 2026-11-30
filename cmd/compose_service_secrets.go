package cmd

import (
	"fmt"
	"slices"

	"github.com/spf13/cobra"
	berth "github.com/tech-arch1tect/berth-go-api-client"
)

var composeAttachSecretCmd = &cobra.Command{
	Use:   "attach-secret <service> <secret>",
	Short: "Give a service one of the stack's secrets",
	Long: `Attach a secret from secrets list to a service. The secret is declared in the
compose file with the path the agent stores it at, if it is not declared yet,
and added to the service, which reads it at /run/secrets/<secret>. With env,
that variable is set to the mounted path, for images that read a *_FILE
variable. The secret must already be set or generated.

Examples:
  berth-cli compose attach-secret -s 1 -n my-stack db db_password --env POSTGRES_PASSWORD_FILE`,
	Args:        cobra.ExactArgs(2),
	RunE:        runComposeAttachSecret,
	Annotations: mcpMetadata("confirm-write", "service", "secret|Secret name from secrets list"),
}

var composeDetachSecretCmd = &cobra.Command{
	Use:   "detach-secret <service> <secret>",
	Short: "Take a secret away from a service",
	Long: `Remove a secret from a service, and with env remove that variable too. The
stack-level declaration stays for other services; remove it with
delete-secret when nothing uses it. The stored secret is not deleted.`,
	Args:        cobra.ExactArgs(2),
	RunE:        runComposeDetachSecret,
	Annotations: mcpMetadata("confirm-write", "service", "secret|Secret name attached to the service"),
}

func init() {
	composeCmd.AddCommand(composeAttachSecretCmd, composeDetachSecretCmd)
	for _, command := range []*cobra.Command{composeAttachSecretCmd, composeDetachSecretCmd} {
		command.Flags().String("env", "", "Environment variable that holds the mounted path, for example POSTGRES_PASSWORD_FILE")
		addYesFlag(command)
	}
}

func serviceSecretNames(service map[string]any) ([]string, error) {
	listed, _ := service["secrets"].([]any)
	names := make([]string, 0, len(listed))
	for _, entry := range listed {
		name, ok := entry.(string)
		if !ok {
			return nil, fmt.Errorf("the service lists secrets with target, uid, gid or mode settings; edit the compose file directly")
		}
		names = append(names, name)
	}
	return names, nil
}

func runComposeAttachSecret(cmd *cobra.Command, args []string) error {
	serviceName, secretName := args[0], args[1]
	target, err := newSecretsTarget(cmd)
	if err != nil {
		return err
	}
	stored, err := target.find(secretName)
	if err != nil {
		return err
	}
	if stored == nil {
		return fmt.Errorf("secret %s is not set for stack %s; set or generate it first", secretName, target.stack)
	}
	resp, _, err := target.client.API.ComposeAPI.ApiV1ServersServeridStacksStacknameComposeGet(target.client.Ctx, target.serverID, target.stack).Execute()
	if err != nil {
		return fmt.Errorf("failed to get compose config: %w", err)
	}
	data := resp.GetData()
	service, exists := data.GetServices()[serviceName]
	if !exists {
		return serviceNotFoundError(data.GetServices(), serviceName)
	}
	names, err := serviceSecretNames(service)
	if err != nil {
		return err
	}

	changes := berth.NewComposeChanges()
	if declared, exists := data.GetSecrets()[secretName]; exists {
		if declared["file"] != stored.Path {
			return fmt.Errorf("the compose file already declares secret %s with a different source; edit or delete that declaration first", secretName)
		}
	} else {
		declaration := berth.NewSecretConfig()
		declaration.SetFile(stored.Path)
		changes.SetSecretChanges(map[string]*berth.SecretConfig{secretName: declaration})
	}
	update := berth.NewServiceChanges()
	if !slices.Contains(names, secretName) {
		update.SetSecrets(append(names, secretName))
	}
	if variable, _ := cmd.Flags().GetString("env"); variable != "" {
		mounted := "/run/secrets/" + secretName
		update.SetEnvironment(map[string]*string{variable: &mounted})
	}
	if !changes.HasSecretChanges() && !update.HasSecrets() && !update.HasEnvironment() {
		return fmt.Errorf("service %s already has secret %s", serviceName, secretName)
	}
	changes.SetServiceChanges(map[string]berth.ServiceChanges{serviceName: *update})
	skipConfirm, _ := cmd.Flags().GetBool("yes")
	if err := updateComposeWithConfirm(target.client, target.serverID, target.stack, changes, skipConfirm); err != nil {
		return err
	}
	fmt.Printf("Attached secret %s to service %s.\n", secretName, serviceName)
	return nil
}

func runComposeDetachSecret(cmd *cobra.Command, args []string) error {
	serviceName, secretName := args[0], args[1]
	target, err := newSecretsTarget(cmd)
	if err != nil {
		return err
	}
	resp, _, err := target.client.API.ComposeAPI.ApiV1ServersServeridStacksStacknameComposeGet(target.client.Ctx, target.serverID, target.stack).Execute()
	if err != nil {
		return fmt.Errorf("failed to get compose config: %w", err)
	}
	data := resp.GetData()
	service, exists := data.GetServices()[serviceName]
	if !exists {
		return serviceNotFoundError(data.GetServices(), serviceName)
	}
	names, err := serviceSecretNames(service)
	if err != nil {
		return err
	}
	if !slices.Contains(names, secretName) {
		return fmt.Errorf("service %s does not have secret %s", serviceName, secretName)
	}
	update := berth.NewServiceChanges()
	update.SetSecrets(slices.DeleteFunc(names, func(name string) bool { return name == secretName }))
	if variable, _ := cmd.Flags().GetString("env"); variable != "" {
		update.SetEnvironment(map[string]*string{variable: nil})
	}
	skipConfirm, _ := cmd.Flags().GetBool("yes")
	if err := updateComposeWithConfirm(target.client, target.serverID, target.stack, serviceChanges(serviceName, *update), skipConfirm); err != nil {
		return err
	}
	fmt.Printf("Detached secret %s from service %s.\n", secretName, serviceName)
	return nil
}
