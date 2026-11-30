package cmd

import (
	"fmt"
	"math"
	"strconv"

	"github.com/spf13/cobra"
)

func addServerIDFlag(cmd *cobra.Command, persistent bool) {
	if persistent {
		cmd.PersistentFlags().StringP("server-id", "s", "", "ID of the Berth server, from the server list (required)")
		cmd.MarkPersistentFlagRequired("server-id")
	} else {
		cmd.Flags().StringP("server-id", "s", "", "ID of the Berth server, from the server list (required)")
		cmd.MarkFlagRequired("server-id")
	}
}

func addStackFlag(cmd *cobra.Command, persistent bool) {
	if persistent {
		cmd.PersistentFlags().StringP("stack", "n", "", "Name of the stack on that server (required)")
		cmd.MarkPersistentFlagRequired("stack")
	} else {
		cmd.Flags().StringP("stack", "n", "", "Name of the stack on that server (required)")
		cmd.MarkFlagRequired("stack")
	}
}

func addYesFlag(cmd *cobra.Command) {
	cmd.Flags().BoolP("yes", "y", false, "Skip confirmation and apply immediately")
}

func getServerID(cmd *cobra.Command) (int32, error) {
	s, err := cmd.Flags().GetString("server-id")
	if err != nil {
		return 0, fmt.Errorf("server-id flag not found: %w", err)
	}
	id, err := strconv.Atoi(s)
	if err != nil || id <= 0 || id > math.MaxInt32 {
		return 0, fmt.Errorf("invalid server ID %q: must be a positive whole number within the allowed range (run %q to see valid IDs)", s, "list servers")
	}
	return int32(id), nil
}

func getServerIDStr(cmd *cobra.Command) string {
	s, _ := cmd.Flags().GetString("server-id")
	return s
}

func getStackName(cmd *cobra.Command) string {
	s, _ := cmd.Flags().GetString("stack")
	return s
}
