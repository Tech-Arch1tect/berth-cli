package cmd

import (
	"fmt"
	"slices"
	"sort"

	"github.com/spf13/cobra"
	berth "github.com/tech-arch1tect/berth-go-api-client"
)

var composeSetHealthcheckCmd = &cobra.Command{
	Use:   "set-healthcheck <service>",
	Short: "Set a service's healthcheck",
	Long: `Replace a service's healthcheck. The test is the command and its arguments as
separate strings, run directly (CMD); with shell it is one shell command line
(CMD-SHELL). Durations use compose syntax, for example 10s or 1m30s. With
disable the image's own healthcheck is turned off instead.

Examples:
  berth-cli compose set-healthcheck -s 1 -n my-stack db --shell --test "pg_isready -U app" --interval 10s --retries 5
  berth-cli compose set-healthcheck -s 1 -n my-stack web --disable`,
	Args:        cobra.ExactArgs(1),
	RunE:        runComposeSetHealthcheck,
	Annotations: mcpMetadata("confirm-write", "service"),
}

var composeRemoveHealthcheckCmd = &cobra.Command{
	Use:         "remove-healthcheck <service>",
	Short:       "Remove a service's healthcheck",
	Long:        `Remove the healthcheck from a service's compose definition, so the image's own healthcheck, if any, applies again.`,
	Args:        cobra.ExactArgs(1),
	RunE:        runComposeRemoveHealthcheck,
	Annotations: mcpMetadata("confirm-write", "service"),
}

var composeAddDependencyCmd = &cobra.Command{
	Use:   "add-dependency <service> <depends-on>",
	Short: "Make a service start after another",
	Long: `Make a service depend on another service of the stack, or change the condition
of an existing dependency. Other dependencies are kept. The condition is
service_started (the default), service_healthy, which needs a healthcheck on the
other service, or service_completed_successfully.

Examples:
  berth-cli compose add-dependency -s 1 -n my-stack web db --condition service_healthy`,
	Args:        cobra.ExactArgs(2),
	RunE:        runComposeAddDependency,
	Annotations: mcpMetadata("confirm-write", "service", "depends-on|Service it must start after"),
}

var composeRemoveDependencyCmd = &cobra.Command{
	Use:         "remove-dependency <service> <depends-on>",
	Short:       "Stop a service depending on another",
	Long:        `Remove one dependency from a service. Its other dependencies are kept; removing the last one removes depends_on.`,
	Args:        cobra.ExactArgs(2),
	RunE:        runComposeRemoveDependency,
	Annotations: mcpMetadata("confirm-write", "service", "depends-on|Service it currently depends on"),
}

var composeSetInitCmd = &cobra.Command{
	Use:   "set-init <service>",
	Short: "Run an init process in a service's containers",
	Long: `Turn init on or off for a service. With init the container starts a small init
process as PID 1 that forwards signals and reaps zombie processes. Turning it
off removes init from the compose file.

Examples:
  berth-cli compose set-init -s 1 -n my-stack worker
  berth-cli compose set-init -s 1 -n my-stack worker --enabled=false`,
	Args:        cobra.ExactArgs(1),
	RunE:        runComposeSetInit,
	Annotations: mcpMetadata("confirm-write", "service"),
}

var dependencyConditions = []string{"service_started", "service_healthy", "service_completed_successfully"}

func init() {
	composeCmd.AddCommand(composeSetHealthcheckCmd, composeRemoveHealthcheckCmd, composeAddDependencyCmd, composeRemoveDependencyCmd, composeSetInitCmd)
	flags := composeSetHealthcheckCmd.Flags()
	flags.StringSlice("test", nil, "Test command and arguments; with shell, one command line")
	flags.Bool("shell", false, "Run the test through the container's shell (CMD-SHELL)")
	flags.String("interval", "", "Time between checks, for example 10s")
	flags.String("timeout", "", "Time one check may take")
	flags.Int32("retries", 0, "Consecutive failures before the container is unhealthy; 0 leaves the compose default")
	flags.String("start-period", "", "Start-up time during which failures do not count")
	flags.String("start-interval", "", "Time between checks during the start period")
	flags.Bool("disable", false, "Turn off the image's healthcheck instead")
	composeAddDependencyCmd.Flags().String("condition", "service_started", "service_started, service_healthy or service_completed_successfully")
	composeAddDependencyCmd.Flags().Bool("restart", false, "Restart this service when the other one is restarted")
	composeSetInitCmd.Flags().Bool("enabled", true, "Run an init process; false removes init")
	for _, command := range []*cobra.Command{composeSetHealthcheckCmd, composeRemoveHealthcheckCmd, composeAddDependencyCmd, composeRemoveDependencyCmd, composeSetInitCmd} {
		addYesFlag(command)
	}
}

func applyServiceChange(cmd *cobra.Command, serviceName string, update *berth.ServiceChanges, done string) error {
	target, err := newSecretsTarget(cmd)
	if err != nil {
		return err
	}
	skipConfirm, _ := cmd.Flags().GetBool("yes")
	if err := updateComposeWithConfirm(target.client, target.serverID, target.stack, serviceChanges(serviceName, *update), skipConfirm); err != nil {
		return err
	}
	fmt.Println(done)
	return nil
}

func runComposeSetHealthcheck(cmd *cobra.Command, args []string) error {
	flags := cmd.Flags()
	healthcheck := berth.NewHealthcheckConfig()
	if disable, _ := flags.GetBool("disable"); disable {
		if flags.Changed("test") {
			return fmt.Errorf("give either test or disable, not both")
		}
		healthcheck.SetDisable(true)
	} else {
		test, _ := flags.GetStringSlice("test")
		if len(test) == 0 {
			return fmt.Errorf("a test command is required, or disable")
		}
		if shell, _ := flags.GetBool("shell"); shell {
			if len(test) != 1 {
				return fmt.Errorf("with shell, give the test as one command line")
			}
			healthcheck.SetTest([]string{"CMD-SHELL", test[0]})
		} else {
			healthcheck.SetTest(append([]string{"CMD"}, test...))
		}
		for flag, set := range map[string]func(string){
			"interval":       healthcheck.SetInterval,
			"timeout":        healthcheck.SetTimeout,
			"start-period":   healthcheck.SetStartPeriod,
			"start-interval": healthcheck.SetStartInterval,
		} {
			if value, _ := flags.GetString(flag); value != "" {
				set(value)
			}
		}
		if retries, _ := flags.GetInt32("retries"); retries > 0 {
			healthcheck.SetRetries(uint64(retries))
		}
	}
	update := berth.NewServiceChanges()
	update.SetHealthcheck(*healthcheck)
	return applyServiceChange(cmd, args[0], update, fmt.Sprintf("Set the healthcheck of service %s.", args[0]))
}

func runComposeRemoveHealthcheck(cmd *cobra.Command, args []string) error {
	update := berth.NewServiceChanges()
	update.SetHealthcheck(*berth.NewHealthcheckConfig())
	return applyServiceChange(cmd, args[0], update, fmt.Sprintf("Removed the healthcheck of service %s.", args[0]))
}

func runComposeSetInit(cmd *cobra.Command, args []string) error {
	enabled, _ := cmd.Flags().GetBool("enabled")
	update := berth.NewServiceChanges()
	update.SetInit(enabled)
	state := "off"
	if enabled {
		state = "on"
	}
	return applyServiceChange(cmd, args[0], update, fmt.Sprintf("Turned init %s for service %s.", state, args[0]))
}

func currentDependencies(cmd *cobra.Command, serviceName string) (map[string]berth.DependsOnConfig, error) {
	target, err := newSecretsTarget(cmd)
	if err != nil {
		return nil, err
	}
	resp, _, err := target.client.API.ComposeAPI.ApiV1ServersServeridStacksStacknameComposeGet(target.client.Ctx, target.serverID, target.stack).Execute()
	if err != nil {
		return nil, fmt.Errorf("failed to get compose config: %w", err)
	}
	data := resp.GetData()
	service, exists := data.GetServices()[serviceName]
	if !exists {
		return nil, serviceNotFoundError(data.GetServices(), serviceName)
	}
	dependencies := map[string]berth.DependsOnConfig{}
	switch listed := service["depends_on"].(type) {
	case nil:
	case []any:
		for _, entry := range listed {
			name, ok := entry.(string)
			if !ok {
				return nil, fmt.Errorf("service %s lists depends_on in a form the CLI cannot read; edit the compose file directly", serviceName)
			}
			condition := "service_started"
			dependencies[name] = berth.DependsOnConfig{Condition: &condition}
		}
	case map[string]any:
		for name, raw := range listed {
			settings, _ := raw.(map[string]any)
			dependency := berth.DependsOnConfig{}
			if condition, ok := settings["condition"].(string); ok {
				dependency.Condition = &condition
			}
			if restart, ok := settings["restart"].(bool); ok {
				dependency.Restart = &restart
			}
			if required, ok := settings["required"].(bool); ok {
				dependency.Required = &required
			}
			dependencies[name] = dependency
		}
	default:
		return nil, fmt.Errorf("service %s lists depends_on in a form the CLI cannot read; edit the compose file directly", serviceName)
	}
	return dependencies, nil
}

func runComposeAddDependency(cmd *cobra.Command, args []string) error {
	serviceName, dependsOn := args[0], args[1]
	if serviceName == dependsOn {
		return fmt.Errorf("a service cannot depend on itself")
	}
	condition, _ := cmd.Flags().GetString("condition")
	if !slices.Contains(dependencyConditions, condition) {
		return fmt.Errorf("condition must be one of %v", dependencyConditions)
	}
	dependencies, err := currentDependencies(cmd, serviceName)
	if err != nil {
		return err
	}
	dependency := berth.DependsOnConfig{Condition: &condition}
	if restart, _ := cmd.Flags().GetBool("restart"); restart {
		dependency.Restart = &restart
	}
	if existing, ok := dependencies[dependsOn]; ok {
		dependency.Required = existing.Required
	}
	dependencies[dependsOn] = dependency
	update := berth.NewServiceChanges()
	update.SetDependsOn(dependencies)
	return applyServiceChange(cmd, serviceName, update, fmt.Sprintf("Service %s now starts after %s (%s).", serviceName, dependsOn, condition))
}

func runComposeRemoveDependency(cmd *cobra.Command, args []string) error {
	serviceName, dependsOn := args[0], args[1]
	dependencies, err := currentDependencies(cmd, serviceName)
	if err != nil {
		return err
	}
	if _, ok := dependencies[dependsOn]; !ok {
		names := make([]string, 0, len(dependencies))
		for name := range dependencies {
			names = append(names, name)
		}
		sort.Strings(names)
		return fmt.Errorf("service %s does not depend on %s; it depends on: %v", serviceName, dependsOn, names)
	}
	delete(dependencies, dependsOn)
	update := berth.NewServiceChanges()
	update.SetDependsOn(dependencies)
	return applyServiceChange(cmd, serviceName, update, fmt.Sprintf("Service %s no longer depends on %s.", serviceName, dependsOn))
}
