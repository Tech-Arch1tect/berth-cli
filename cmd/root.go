package cmd

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"

	"github.com/Tech-Arch1tect/berth-cli/pkg/client"
	"github.com/Tech-Arch1tect/berth-cli/pkg/config"
	"github.com/Tech-Arch1tect/berth-cli/pkg/output"
	"github.com/spf13/cobra"
	berth "github.com/tech-arch1tect/berth-go-api-client"
)

var (
	flagAPIKey   string
	flagServer   string
	flagInsecure bool
	flagOutput   string
	flagVerbose  bool
	flagNoColour bool
)

var rootCmd = &cobra.Command{
	Use:     "berth-cli",
	Short:   "Berth CLI - Manage Docker stacks remotely",
	Version: Version,
	Long: `A command-line interface for managing Docker stacks through the Berth platform.

Configuration is loaded from (in priority order):
  1. CLI flags
  2. Environment variables (BERTH_SERVER_URL, BERTH_API_KEY, BERTH_INSECURE)
  3. ./berth-cli.yaml
  4. ~/.config/berth-cli/config.yaml
  5. ~/.berth-cli.yaml

Shell completion scripts for bash, zsh, fish and powershell are generated
by the 'berth-cli completion' command.`,
	SilenceUsage:  true,
	SilenceErrors: true,
}

func Execute() error {
	err := rootCmd.Execute()
	var apiErr *berth.GenericOpenAPIError
	if !errors.As(err, &apiErr) {
		return err
	}
	var body struct {
		Error struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	if json.Unmarshal(apiErr.Body(), &body) != nil || body.Error.Message == "" {
		return err
	}
	return fmt.Errorf("%w: %s", err, body.Error.Message)
}

func init() {
	rootCmd.PersistentFlags().StringVar(&flagAPIKey, "api-key", "", "Berth API key")
	rootCmd.PersistentFlags().StringVar(&flagServer, "server", "", "Berth server URL")
	rootCmd.PersistentFlags().BoolVar(&flagInsecure, "insecure", false, "Skip TLS certificate verification")
	rootCmd.PersistentFlags().StringVarP(&flagOutput, "output", "o", "table", "Output format: table, json")
	rootCmd.PersistentFlags().BoolVarP(&flagVerbose, "verbose", "v", false, "Enable verbose output (show HTTP requests)")
	rootCmd.PersistentFlags().BoolVar(&flagNoColour, "no-colour", false, "Disable coloured output")
}

func loadConfig(cmd *cobra.Command) (*config.Config, error) {
	if os.Getenv("BERTH_MCP_CHILD") == "1" {
		return config.LoadMCP()
	}
	insecureSet := cmd.Flags().Changed("insecure")
	return config.Load(flagServer, flagAPIKey, flagInsecure, insecureSet, flagVerbose)
}

func newClient(cmd *cobra.Command) (*client.Client, error) {
	cfg, err := loadConfig(cmd)
	if err != nil {
		return nil, err
	}
	return newCheckedClient(cfg)
}

func getOutputFormat() (output.Format, error) {
	return output.ParseFormat(flagOutput)
}
