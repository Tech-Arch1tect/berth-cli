package cmd

import (
	"fmt"
	"net"
	"os"
	"strconv"

	"github.com/Tech-Arch1tect/berth-cli/pkg/output"
	"github.com/spf13/cobra"
)

var serverCmd = &cobra.Command{
	Use:         "server",
	Short:       "Read one server's details and stack health",
	Annotations: mcpTransportMetadata(),
}

var serverShowCmd = &cobra.Command{
	Use:   "show",
	Short: "Show a server's details",
	Long: `Show one server: name, description, agent host and port, whether TLS
verification is skipped, whether it is active and has backups enabled, and its
agent certificate (fingerprints, issue and expiry dates). Find server IDs with
berth_list_servers.`,
	Args:        cobra.NoArgs,
	RunE:        runServerShow,
	Annotations: mcpMetadata("read"),
}

var serverStatsCmd = &cobra.Command{
	Use:   "stats",
	Short: "Count a server's healthy and unhealthy stacks",
	Long: `Count the stacks on one server: total, healthy and unhealthy, using the same
aggregate health as the stack list. Find server IDs with berth_list_servers.`,
	Args:        cobra.NoArgs,
	RunE:        runServerStats,
	Annotations: mcpMetadata("read"),
}

func init() {
	rootCmd.AddCommand(serverCmd)
	for _, command := range []*cobra.Command{serverShowCmd, serverStatsCmd} {
		serverCmd.AddCommand(command)
		addServerIDFlag(command, false)
	}
}

func runServerShow(cmd *cobra.Command, _ []string) error {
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
	resp, _, err := c.API.ServersAPI.ApiV1ServersServeridGet(c.Ctx, serverID).Execute()
	if err != nil {
		return fmt.Errorf("failed to read server: %w", err)
	}
	if !resp.Success {
		return fmt.Errorf("failed to read server: API returned success=false")
	}
	printer := output.NewWithColour(format, output.ColourSupported(flagNoColour))
	if format == output.FormatJSON {
		return printer.Print(os.Stdout, resp.Data)
	}
	server := resp.Data.Server
	expires := server.GetAgentCertExpiresAt()
	if expires == "" {
		expires = "n/a"
	}
	return printer.Print(os.Stdout, &output.TableData{
		Columns: []output.Column{
			{Header: "ID", Field: "id"},
			{Header: "Name", Field: "name"},
			{Header: "Agent", Field: "agent"},
			{Header: "Active", Field: "active", Colour: output.BoolColour},
			{Header: "TLS Skip", Field: "tls_skip"},
			{Header: "Backups", Field: "backups", Colour: output.BoolColour},
			{Header: "Agent Cert Expires", Field: "expires"},
		},
		Rows: []map[string]any{{
			"id": server.Id, "name": server.Name, "agent": net.JoinHostPort(server.Host, strconv.Itoa(int(server.Port))),
			"active": server.IsActive, "tls_skip": server.SkipSslVerification, "backups": server.BackupsEnabled, "expires": expires,
		}},
	})
}

func runServerStats(cmd *cobra.Command, _ []string) error {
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
	resp, _, err := c.API.ServersAPI.ApiV1ServersServeridStatisticsGet(c.Ctx, serverID).Execute()
	if err != nil {
		return fmt.Errorf("failed to read server statistics: %w", err)
	}
	if !resp.Success {
		return fmt.Errorf("failed to read server statistics: API returned success=false")
	}
	printer := output.NewWithColour(format, output.ColourSupported(flagNoColour))
	if format == output.FormatJSON {
		return printer.Print(os.Stdout, resp.Data)
	}
	stats := resp.Data.Statistics
	_, err = fmt.Fprintf(os.Stdout, "Stacks: %d total, %d healthy, %d unhealthy\n", stats.TotalStacks, stats.HealthyStacks, stats.UnhealthyStacks)
	return err
}
