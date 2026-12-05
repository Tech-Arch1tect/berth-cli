package cmd

import (
	"fmt"
	"os"
	"strconv"
	"time"

	"github.com/Tech-Arch1tect/berth-cli/pkg/output"
	"github.com/spf13/cobra"
	berth "github.com/tech-arch1tect/berth-go-api-client"
)

var statsCmd = &cobra.Command{
	Use:   "stats [service]",
	Short: "Read one stack resource statistics snapshot",
	Long: "Read one stack resource statistics snapshot, optionally selecting a service or exact API container name. " +
		"Rates cover the last sample_window_seconds. null means not measured, not running or, for a limit, no limit set; 0 is a measured zero. " +
		"JSON output is a summary per container; detail returns every field the API reports, such as page cache, swap and page faults.",
	Args:        cobra.RangeArgs(0, 1),
	RunE:        runStats,
	Annotations: mcpMetadata("read", "service?"),
}

func init() {
	rootCmd.AddCommand(statsCmd)
	addServerIDFlag(statsCmd, false)
	addStackFlag(statsCmd, false)
	statsCmd.Flags().String("container", "", "Select an exact API container name")
	statsCmd.Flags().Bool("detail", false, "Return every field the API reports instead of the summary")
}

type statsHostSummary struct {
	CPUCores             *int32   `json:"cpu_cores"`
	MemoryTotalBytes     *uint64  `json:"memory_total_bytes"`
	MemoryAvailableBytes *uint64  `json:"memory_available_bytes"`
	Load1                *float64 `json:"load_1"`
	Load5                *float64 `json:"load_5"`
	Load15               *float64 `json:"load_15"`
}

type statsContainerSummary struct {
	Service                 string     `json:"service"`
	Container               string     `json:"container"`
	State                   string     `json:"state"`
	StartedAt               *time.Time `json:"started_at"`
	CPUCores                *float64   `json:"cpu_cores"`
	CPULimitCores           *float64   `json:"cpu_limit_cores"`
	CPUPercentOfLimit       *float64   `json:"cpu_percent_of_limit"`
	CPUThrottledPercent     *float64   `json:"cpu_throttled_percent"`
	MemoryBytes             *uint64    `json:"memory_bytes"`
	MemoryLimitBytes        *uint64    `json:"memory_limit_bytes"`
	MemoryPercentOfLimit    *float64   `json:"memory_percent_of_limit"`
	NetworkRxBytesPerSecond *float64   `json:"network_rx_bytes_per_second"`
	NetworkTxBytesPerSecond *float64   `json:"network_tx_bytes_per_second"`
	DiskReadBytesPerSecond  *float64   `json:"disk_read_bytes_per_second"`
	DiskWriteBytesPerSecond *float64   `json:"disk_write_bytes_per_second"`
	OOMKills                *uint64    `json:"oom_kills"`
}

type statsSummary struct {
	Stack               string                  `json:"stack"`
	CollectedAt         time.Time               `json:"collected_at"`
	SampleWindowSeconds float64                 `json:"sample_window_seconds"`
	Host                statsHostSummary        `json:"host"`
	Containers          []statsContainerSummary `json:"containers"`
}

func runStats(cmd *cobra.Command, args []string) error {
	serverID, err := getServerID(cmd)
	if err != nil {
		return err
	}
	stackName := getStackName(cmd)
	if stackName == "" {
		return fmt.Errorf("stack name must not be empty")
	}
	serviceName := ""
	if len(args) > 0 {
		serviceName = args[0]
		if serviceName == "" {
			return fmt.Errorf("service name must not be empty")
		}
	}
	containerName, _ := cmd.Flags().GetString("container")
	if cmd.Flags().Changed("container") && containerName == "" {
		return fmt.Errorf("container name must not be empty")
	}
	detail, _ := cmd.Flags().GetBool("detail")
	if flagOutput == "" {
		return fmt.Errorf("output format must not be empty")
	}
	format, err := getOutputFormat()
	if err != nil {
		return err
	}
	c, err := newClient(cmd)
	if err != nil {
		return err
	}
	resp, _, err := c.API.StacksAPI.ApiV1ServersServeridStacksStacknameStatsGet(c.Ctx, serverID, stackName).Execute()
	if err != nil {
		return fmt.Errorf("failed to read stack stats: %w", err)
	}
	if resp == nil {
		return fmt.Errorf("failed to read stack stats: API returned no response")
	}
	if !resp.Success {
		return fmt.Errorf("failed to read stack stats: API returned success=false")
	}
	data := resp.GetData()
	if serviceName != "" {
		selected := data.Containers[:0]
		for i := range data.Containers {
			if data.Containers[i].ServiceName == serviceName {
				selected = append(selected, data.Containers[i])
			}
		}
		if len(selected) == 0 {
			return fmt.Errorf("service %q not found in stack %q", serviceName, stackName)
		}
		data.Containers = selected
	}
	if containerName != "" {
		found := false
		for i := range data.Containers {
			if data.Containers[i].Name == containerName {
				data.Containers = data.Containers[i : i+1]
				found = true
				break
			}
		}
		if !found {
			return fmt.Errorf("container %q not found in selected services of stack %q", containerName, stackName)
		}
	}
	if data.Containers == nil {
		data.Containers = []berth.ContainerStats{}
	}
	printer := output.NewWithColour(format, output.ColourSupported(flagNoColour))
	if format == output.FormatJSON {
		if detail {
			return printer.Print(os.Stdout, data)
		}
		return printer.Print(os.Stdout, summariseStats(data))
	}
	if _, err := fmt.Fprintf(os.Stdout, "Stack: %s\nCollected at: %s\nSample window: %s s\n\nHOST context\nCPU cores: %s\nMemory available: %s\nMemory total: %s\nLoad (1/5/15 min): %s / %s / %s\n\nCONTAINERS in snapshot\n",
		data.StackName, data.CollectedAt.Format(time.RFC3339Nano), statsNumber(rounded(float64(data.SampleWindowSeconds))),
		statsInt(data.Host.CpuCores.Get()), statsBytes(data.Host.MemoryAvailableBytes.Get()), statsBytes(data.Host.MemoryTotalBytes.Get()),
		statsNumber(roundedFloat32(data.Host.Load1)), statsNumber(roundedFloat32(data.Host.Load5)), statsNumber(roundedFloat32(data.Host.Load15))); err != nil {
		return err
	}
	table := &output.TableData{
		Columns: []output.Column{
			{Header: "Service", Field: "service"},
			{Header: "Container", Field: "container"},
			{Header: "State", Field: "state"},
			{Header: "Started", Field: "started"},
			{Header: "CPU cores", Field: "cpu"},
			{Header: "Memory working set", Field: "memory"},
			{Header: "Memory limit", Field: "limit"},
			{Header: "Network Rx B/s", Field: "rx"},
			{Header: "Network Tx B/s", Field: "tx"},
			{Header: "Block read B/s", Field: "read"},
			{Header: "Block write B/s", Field: "write"},
		},
		Rows: make([]map[string]any, 0, len(data.Containers)),
	}
	for i := range data.Containers {
		container := &data.Containers[i]
		started := "n/a"
		if value := container.StartedAt.Get(); value != nil {
			started = value.Format(time.RFC3339)
		}
		limit := statsBytes(container.MemoryLimitBytes.Get())
		if container.MemoryLimitBytes.Get() == nil && container.MemoryWorkingSetBytes.Get() != nil {
			limit = "none"
		}
		table.Rows = append(table.Rows, map[string]any{
			"service": container.ServiceName, "container": container.Name, "state": container.State, "started": started,
			"cpu":    statsNumber(roundedFloat32(container.CpuUsageCores)),
			"memory": statsBytes(container.MemoryWorkingSetBytes.Get()),
			"limit":  limit,
			"rx":     statsNumber(roundedFloat32(container.NetworkRxBytesPerSecond)),
			"tx":     statsNumber(roundedFloat32(container.NetworkTxBytesPerSecond)),
			"read":   statsNumber(roundedFloat32(container.BlockReadBytesPerSecond)),
			"write":  statsNumber(roundedFloat32(container.BlockWriteBytesPerSecond)),
		})
	}
	if len(table.Rows) == 0 {
		return printer.PrintEmpty(os.Stdout, "No containers in snapshot.")
	}
	return printer.Print(os.Stdout, table)
}

func summariseStats(data berth.StackStats) statsSummary {
	summary := statsSummary{
		Stack:               data.StackName,
		CollectedAt:         data.CollectedAt,
		SampleWindowSeconds: *rounded(float64(data.SampleWindowSeconds)),
		Host: statsHostSummary{
			CPUCores:             data.Host.CpuCores.Get(),
			MemoryTotalBytes:     data.Host.MemoryTotalBytes.Get(),
			MemoryAvailableBytes: data.Host.MemoryAvailableBytes.Get(),
			Load1:                roundedFloat32(data.Host.Load1),
			Load5:                roundedFloat32(data.Host.Load5),
			Load15:               roundedFloat32(data.Host.Load15),
		},
		Containers: make([]statsContainerSummary, 0, len(data.Containers)),
	}
	for i := range data.Containers {
		container := &data.Containers[i]
		summary.Containers = append(summary.Containers, statsContainerSummary{
			Service:                 container.ServiceName,
			Container:               container.Name,
			State:                   container.State,
			StartedAt:               container.StartedAt.Get(),
			CPUCores:                roundedFloat32(container.CpuUsageCores),
			CPULimitCores:           roundedFloat32(container.CpuLimitCores),
			CPUPercentOfLimit:       roundedFloat32(container.CpuPercentOfLimit),
			CPUThrottledPercent:     roundedFloat32(container.CpuThrottledPercent),
			MemoryBytes:             container.MemoryWorkingSetBytes.Get(),
			MemoryLimitBytes:        container.MemoryLimitBytes.Get(),
			MemoryPercentOfLimit:    roundedFloat32(container.MemoryPercentOfLimit),
			NetworkRxBytesPerSecond: roundedFloat32(container.NetworkRxBytesPerSecond),
			NetworkTxBytesPerSecond: roundedFloat32(container.NetworkTxBytesPerSecond),
			DiskReadBytesPerSecond:  roundedFloat32(container.BlockReadBytesPerSecond),
			DiskWriteBytesPerSecond: roundedFloat32(container.BlockWriteBytesPerSecond),
			OOMKills:                container.OomKills.Get(),
		})
	}
	return summary
}

func roundedFloat32(value berth.NullableFloat32) *float64 {
	if number := value.Get(); number != nil {
		return rounded(float64(*number))
	}
	return nil
}

func rounded(value float64) *float64 {
	parsed, _ := strconv.ParseFloat(strconv.FormatFloat(value, 'g', 3, 64), 64)
	return &parsed
}

func statsNumber(value *float64) string {
	if value == nil {
		return "n/a"
	}
	return strconv.FormatFloat(*value, 'g', -1, 64)
}

func statsInt(value *int32) string {
	if value == nil {
		return "n/a"
	}
	return strconv.Itoa(int(*value))
}

func statsBytes(value *uint64) string {
	if value == nil {
		return "n/a"
	}
	return strconv.FormatUint(*value, 10) + " B"
}
