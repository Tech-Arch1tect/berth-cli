package cmd

import (
	"fmt"
	"math"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/Tech-Arch1tect/berth-cli/pkg/output"
	"github.com/spf13/cobra"
	berth "github.com/tech-arch1tect/berth-go-api-client"
)

var vulnSeverities = []string{"Critical", "High", "Medium", "Low", "Negligible", "Unknown"}

var vulnscanCmd = &cobra.Command{
	Use:         "vulnscan",
	Short:       "Read and start stack vulnerability scans",
	Annotations: mcpTransportMetadata(),
}

var vulnscanShowCmd = &cobra.Command{
	Use:   "show",
	Short: "Show the findings of a stack vulnerability scan",
	Long: `Show the latest vulnerability scan of a stack, or an earlier scan of the same
stack by its ID. The result has the scan's status, timing, scanner version and
coverage, the images that could not be scanned with the reason, the count of
findings by severity (present once the scan is completed or partial; for a
partial scan the counts cover only the images that were scanned), and the
findings themselves:
vulnerability ID, severity, CVSS score, package, installed and fixed versions,
image and description. Findings are ordered from most to least severe and can
be narrowed by minimum severity, package or image; the result states how many
findings matched and how many are shown.`,
	Args:        cobra.NoArgs,
	RunE:        runVulnscanShow,
	Annotations: mcpMetadata("read"),
}

var vulnscanHistoryCmd = &cobra.Command{
	Use:   "history",
	Short: "List a stack's vulnerability scans",
	Long: `List a stack's vulnerability scans, newest first, one page at a time, with
each scan's ID, status, timing, services, images that could not be scanned and
count of findings by severity. The result states the page and page size the
server applied (it allows at most 100 per page) and how many scans the stack
has in total.`,
	Args:        cobra.NoArgs,
	RunE:        runVulnscanHistory,
	Annotations: mcpMetadata("read"),
}

var vulnscanCompareCmd = &cobra.Command{
	Use:   "compare <base-scan-id> <compare-scan-id>",
	Short: "Compare two vulnerability scans of a stack",
	Long: `Compare two vulnerability scans of the same stack: the findings that are new
in the compare scan, the findings it no longer has, and how many are unchanged.
The result says whether both scans covered the same images and whether the
scanner database changed between them, since either can explain differences
that no image change caused. New and fixed findings are ordered from most to
least severe.`,
	Args:        cobra.ExactArgs(2),
	RunE:        runVulnscanCompare,
	Annotations: mcpMetadata("read", "base-scan-id|ID of the earlier scan, from the scan history", "compare-scan-id|ID of the later scan, from the scan history"),
}

var vulnscanStartCmd = &cobra.Command{
	Use:   "start",
	Short: "Start a vulnerability scan of a stack",
	Long: `Start a vulnerability scan of a stack's images, or of chosen services only. The
scan runs in the background on the agent and changes nothing in the stack. The
result is the new scan with its ID and status; read its findings with the show
command and that scan ID once its status is completed.`,
	Args:        cobra.NoArgs,
	RunE:        runVulnscanStart,
	Annotations: mcpMetadata("write"),
}

func init() {
	rootCmd.AddCommand(vulnscanCmd)
	vulnscanCmd.AddCommand(vulnscanShowCmd, vulnscanHistoryCmd, vulnscanCompareCmd, vulnscanStartCmd)
	for _, command := range []*cobra.Command{vulnscanShowCmd, vulnscanHistoryCmd, vulnscanStartCmd} {
		addServerIDFlag(command, false)
		addStackFlag(command, false)
	}
	vulnscanShowCmd.Flags().Int32("scan-id", 0, "Scan ID from the scan history; omit or 0 for the latest scan")
	vulnscanShowCmd.Flags().String("severity", "unknown", "Minimum severity to show: critical, high, medium, low, negligible or unknown (everything)")
	vulnscanShowCmd.Flags().String("package", "", "Show only packages whose name contains this text")
	vulnscanShowCmd.Flags().String("image", "", "Show only images whose name contains this text")
	vulnscanShowCmd.Flags().Int32("limit", 100, "Maximum number of findings to show")
	vulnscanCompareCmd.Flags().Int32("limit", 100, "Maximum number of new and of fixed findings to show")
	vulnscanStartCmd.Flags().StringSlice("services", nil, "Services to scan (comma-separated); omit to scan the whole stack")
	vulnscanHistoryCmd.Flags().Int32("page", 1, "Page of the history to show, starting at 1")
	vulnscanHistoryCmd.Flags().Int32("page-size", 25, "Scans per page, at most 100")
}

type vulnscanScan struct {
	ID             int32                 `json:"id"`
	ServerID       int32                 `json:"server_id"`
	Stack          string                `json:"stack"`
	Status         string                `json:"status"`
	Error          string                `json:"error,omitempty"`
	Services       []string              `json:"services"`
	StartedAt      time.Time             `json:"started_at"`
	CompletedAt    *time.Time            `json:"completed_at"`
	TotalImages    int32                 `json:"total_images"`
	ScannedImages  int32                 `json:"scanned_images"`
	FullCoverage   bool                  `json:"full_coverage"`
	ScannerVersion string                `json:"scanner_version,omitempty"`
	ScannerDBBuilt *time.Time            `json:"scanner_db_built"`
	FailedImages   []vulnscanFailedImage `json:"failed_images"`
}

type vulnscanFailedImage struct {
	Image string `json:"image"`
	Error string `json:"error"`
}

type vulnscanFinding struct {
	ID               string   `json:"vulnerability_id"`
	Severity         string   `json:"severity"`
	CVSS             *float32 `json:"cvss"`
	Package          string   `json:"package"`
	InstalledVersion string   `json:"installed_version"`
	FixedVersion     string   `json:"fixed_version,omitempty"`
	Image            string   `json:"image"`
	Location         string   `json:"location,omitempty"`
	Source           string   `json:"source,omitempty"`
	Description      string   `json:"description,omitempty"`
}

type vulnscanSummary struct {
	Critical   int `json:"critical"`
	High       int `json:"high"`
	Medium     int `json:"medium"`
	Low        int `json:"low"`
	Negligible int `json:"negligible"`
	Unknown    int `json:"unknown"`
	Total      int `json:"total"`
}

func vulnscanScanOf(scan berth.ImageScan) vulnscanScan {
	services := []string{}
	seen := map[string]bool{}
	for _, image := range scan.ServiceImages {
		if !seen[image.ServiceName] {
			seen[image.ServiceName] = true
			services = append(services, image.ServiceName)
		}
	}
	if len(services) == 0 && scan.GetServiceFilter() != "" {
		services = strings.Split(scan.GetServiceFilter(), ",")
	}
	sort.Strings(services)
	result := vulnscanScan{
		ID: scan.Id, ServerID: scan.ServerId, Stack: scan.StackName, Status: scan.Status, Services: services,
		StartedAt: scan.StartedAt, CompletedAt: scan.CompletedAt.Get(), TotalImages: scan.TotalImages,
		ScannedImages: scan.ScannedImages, FullCoverage: scan.FullCoverage, ScannerVersion: scan.GetScannerVersion(),
		ScannerDBBuilt: scan.ScannerDbBuilt.Get(),
	}
	result.Error = scan.GetErrorMessage()
	result.FailedImages = []vulnscanFailedImage{}
	for _, failure := range scan.FailedImages {
		result.FailedImages = append(result.FailedImages, vulnscanFailedImage{failure.ImageName, failure.Error})
	}
	return result
}

func vulnscanSeverityRank(severity string) int {
	for index, known := range vulnSeverities {
		if strings.EqualFold(severity, known) {
			return index
		}
	}
	return len(vulnSeverities) - 1
}

func vulnscanFindingsOf(vulnerabilities []berth.ImageVulnerability) []vulnscanFinding {
	findings := make([]vulnscanFinding, 0, len(vulnerabilities))
	for _, v := range vulnerabilities {
		findings = append(findings, vulnscanFinding{
			ID: v.VulnerabilityId, Severity: v.Severity, CVSS: v.Cvss, Package: v.Package, InstalledVersion: v.InstalledVersion,
			FixedVersion: v.GetFixedVersion(), Image: v.ImageName, Location: v.GetLocation(), Source: v.GetDataSource(),
			Description: v.GetDescription(),
		})
	}
	sort.SliceStable(findings, func(i, j int) bool {
		ri, rj := vulnscanSeverityRank(findings[i].Severity), vulnscanSeverityRank(findings[j].Severity)
		if ri != rj {
			return ri < rj
		}
		ci, cj := float32(-1), float32(-1)
		if findings[i].CVSS != nil {
			ci = *findings[i].CVSS
		}
		if findings[j].CVSS != nil {
			cj = *findings[j].CVSS
		}
		if ci != cj {
			return ci > cj
		}
		return findings[i].ID < findings[j].ID
	})
	return findings
}

func vulnscanSummaryOf(findings []vulnscanFinding) vulnscanSummary {
	var summary vulnscanSummary
	counters := []*int{&summary.Critical, &summary.High, &summary.Medium, &summary.Low, &summary.Negligible, &summary.Unknown}
	for _, finding := range findings {
		*counters[vulnscanSeverityRank(finding.Severity)]++
	}
	summary.Total = len(findings)
	return summary
}

func vulnscanApiSummary(summary berth.NullableVulnerabilitySummary) *vulnscanSummary {
	value := summary.Get()
	if value == nil {
		return nil
	}
	return &vulnscanSummary{
		Critical: int(value.Critical), High: int(value.High), Medium: int(value.Medium), Low: int(value.Low),
		Negligible: int(value.Negligible), Unknown: int(value.Unknown), Total: int(value.Total),
	}
}

func vulnscanLimit(cmd *cobra.Command) (int, error) {
	limit, _ := cmd.Flags().GetInt32("limit")
	if limit < 1 {
		return 0, fmt.Errorf("limit must be at least 1")
	}
	return int(limit), nil
}

func vulnscanScanID(text string) (int32, error) {
	id, err := strconv.Atoi(text)
	if err != nil || id <= 0 || id > math.MaxInt32 {
		return 0, fmt.Errorf("invalid scan ID %q: must be a positive whole number", text)
	}
	return int32(id), nil
}

func runVulnscanShow(cmd *cobra.Command, _ []string) error {
	serverID, err := getServerID(cmd)
	if err != nil {
		return err
	}
	stackName := getStackName(cmd)
	if stackName == "" {
		return fmt.Errorf("stack name must not be empty")
	}
	scanID, _ := cmd.Flags().GetInt32("scan-id")
	if scanID < 0 {
		return fmt.Errorf("scan ID must not be negative")
	}
	severity, _ := cmd.Flags().GetString("severity")
	minimum := -1
	for index, known := range vulnSeverities {
		if strings.EqualFold(severity, known) {
			minimum = index
		}
	}
	if minimum < 0 {
		return fmt.Errorf("invalid severity %q (valid: critical, high, medium, low, negligible, unknown)", severity)
	}
	limit, err := vulnscanLimit(cmd)
	if err != nil {
		return err
	}
	packageText, _ := cmd.Flags().GetString("package")
	imageText, _ := cmd.Flags().GetString("image")
	format, err := getOutputFormat()
	if err != nil {
		return err
	}
	c, err := newClient(cmd)
	if err != nil {
		return err
	}
	var scan berth.ImageScan
	if scanID != 0 {
		resp, _, err := c.API.VulnscanAPI.ApiV1VulnscanScanidGet(c.Ctx, scanID).Execute()
		if err != nil {
			return fmt.Errorf("failed to read vulnerability scan: %w", err)
		}
		if !resp.Success {
			return fmt.Errorf("failed to read vulnerability scan: API returned success=false")
		}
		scan = resp.Data.Scan
		if scan.ServerId != serverID || scan.StackName != stackName {
			return fmt.Errorf("scan %d does not belong to stack %q on server %d", scanID, stackName, serverID)
		}
	} else {
		resp, _, err := c.API.VulnscanAPI.ApiV1ServersServeridStacksStacknameVulnscanGet(c.Ctx, serverID, stackName).Execute()
		if err != nil {
			return fmt.Errorf("failed to read vulnerability scan: %w", err)
		}
		if !resp.Success {
			return fmt.Errorf("failed to read vulnerability scan: API returned success=false")
		}
		scan = resp.Data.Scan
	}
	findings := vulnscanFindingsOf(scan.Vulnerabilities)
	var summary *vulnscanSummary
	if scan.Status == "completed" || scan.Status == "partial" {
		counts := vulnscanSummaryOf(findings)
		summary = &counts
	}
	matched := []vulnscanFinding{}
	for _, finding := range findings {
		if vulnscanSeverityRank(finding.Severity) <= minimum &&
			strings.Contains(strings.ToLower(finding.Package), strings.ToLower(packageText)) &&
			strings.Contains(strings.ToLower(finding.Image), strings.ToLower(imageText)) {
			matched = append(matched, finding)
		}
	}
	shown := matched[:min(limit, len(matched))]
	result := struct {
		Scan     vulnscanScan      `json:"scan"`
		Summary  *vulnscanSummary  `json:"summary"`
		Matched  int               `json:"matched"`
		Shown    int               `json:"shown"`
		Findings []vulnscanFinding `json:"findings"`
	}{vulnscanScanOf(scan), summary, len(matched), len(shown), shown}
	printer := output.NewWithColour(format, output.ColourSupported(flagNoColour))
	if format == output.FormatJSON {
		return printer.Print(os.Stdout, result)
	}
	fmt.Fprintf(os.Stdout, "Scan %d (%s), started %s\n", scan.Id, scan.Status, scan.StartedAt.Format(time.RFC3339))
	if summary == nil {
		fmt.Fprintf(os.Stdout, "No severity counts: the scan status is %s, not completed or partial\n", scan.Status)
	} else {
		fmt.Fprintf(os.Stdout, "Critical %d, High %d, Medium %d, Low %d, Negligible %d, Unknown %d, Total %d\n",
			summary.Critical, summary.High, summary.Medium, summary.Low, summary.Negligible, summary.Unknown, summary.Total)
	}
	if len(scan.FailedImages) > 0 {
		if summary != nil {
			fmt.Fprintf(os.Stdout, "Counts cover %d of %d images; these could not be scanned:\n", scan.TotalImages-int32(len(scan.FailedImages)), scan.TotalImages)
		} else {
			fmt.Fprintln(os.Stdout, "These images could not be scanned:")
		}
		for _, failure := range scan.FailedImages {
			fmt.Fprintf(os.Stdout, "  - %s: %s\n", failure.ImageName, failure.Error)
		}
	}
	fmt.Fprintf(os.Stdout, "Showing %d of %d matching findings\n\n", len(shown), len(matched))
	if len(shown) == 0 {
		return nil
	}
	return printer.Print(os.Stdout, vulnscanFindingTable(shown))
}

func vulnscanFindingTable(findings []vulnscanFinding) *output.TableData {
	table := &output.TableData{
		Columns: []output.Column{
			{Header: "Severity", Field: "severity"},
			{Header: "CVSS", Field: "cvss"},
			{Header: "Vulnerability", Field: "id"},
			{Header: "Package", Field: "package"},
			{Header: "Installed", Field: "installed"},
			{Header: "Fixed", Field: "fixed"},
			{Header: "Image", Field: "image"},
		},
	}
	for _, finding := range findings {
		cvss, fixed := "n/a", "n/a"
		if finding.CVSS != nil {
			cvss = strconv.FormatFloat(float64(*finding.CVSS), 'f', 1, 32)
		}
		if finding.FixedVersion != "" {
			fixed = finding.FixedVersion
		}
		table.Rows = append(table.Rows, map[string]any{
			"severity": finding.Severity, "cvss": cvss, "id": finding.ID, "package": finding.Package,
			"installed": finding.InstalledVersion, "fixed": fixed, "image": finding.Image,
		})
	}
	return table
}

func runVulnscanHistory(cmd *cobra.Command, _ []string) error {
	serverID, err := getServerID(cmd)
	if err != nil {
		return err
	}
	stackName := getStackName(cmd)
	if stackName == "" {
		return fmt.Errorf("stack name must not be empty")
	}
	page, _ := cmd.Flags().GetInt32("page")
	pageSize, _ := cmd.Flags().GetInt32("page-size")
	if page < 1 || pageSize < 1 {
		return fmt.Errorf("page and page-size must be at least 1")
	}
	format, err := getOutputFormat()
	if err != nil {
		return err
	}
	c, err := newClient(cmd)
	if err != nil {
		return err
	}
	resp, _, err := c.API.VulnscanAPI.ApiV1ServersServeridStacksStacknameVulnscanHistoryGet(c.Ctx, serverID, stackName).Page(page).PageSize(pageSize).Execute()
	if err != nil {
		return fmt.Errorf("failed to list vulnerability scans: %w", err)
	}
	if !resp.Success {
		return fmt.Errorf("failed to list vulnerability scans: API returned success=false")
	}
	type entry struct {
		vulnscanScan
		Summary *vulnscanSummary `json:"summary"`
	}
	scans := make([]entry, 0, len(resp.Data.Scans))
	for _, scan := range resp.Data.Scans {
		scans = append(scans, entry{vulnscanScanOf(scan.Scan), vulnscanApiSummary(scan.Summary)})
	}
	result := struct {
		Page     int32   `json:"page"`
		PageSize int32   `json:"page_size"`
		Total    int64   `json:"total"`
		Scans    []entry `json:"scans"`
	}{resp.Data.Page, resp.Data.PageSize, resp.Data.Total, scans}
	printer := output.NewWithColour(format, output.ColourSupported(flagNoColour))
	if format == output.FormatJSON {
		return printer.Print(os.Stdout, result)
	}
	pages := (result.Total + int64(max(result.PageSize, 1)) - 1) / int64(max(result.PageSize, 1))
	fmt.Fprintf(os.Stdout, "Page %d of %d (%d scans, %d per page)\n", result.Page, pages, result.Total, result.PageSize)
	if len(scans) == 0 {
		return printer.PrintEmpty(os.Stdout, "No vulnerability scans on this page.")
	}
	table := &output.TableData{
		Columns: []output.Column{
			{Header: "ID", Field: "id"},
			{Header: "Status", Field: "status"},
			{Header: "Started", Field: "started"},
			{Header: "Services", Field: "services"},
			{Header: "Critical", Field: "critical"},
			{Header: "High", Field: "high"},
			{Header: "Total", Field: "total"},
		},
	}
	for _, scan := range scans {
		row := map[string]any{
			"id": scan.ID, "status": scan.Status, "started": scan.StartedAt.Format(time.RFC3339),
			"services": strings.Join(scan.Services, ","), "critical": "n/a", "high": "n/a", "total": "n/a",
		}
		if scan.Summary != nil {
			row["critical"], row["high"], row["total"] = scan.Summary.Critical, scan.Summary.High, scan.Summary.Total
		}
		table.Rows = append(table.Rows, row)
	}
	return printer.Print(os.Stdout, table)
}

func runVulnscanCompare(cmd *cobra.Command, args []string) error {
	baseID, err := vulnscanScanID(args[0])
	if err != nil {
		return err
	}
	compareID, err := vulnscanScanID(args[1])
	if err != nil {
		return err
	}
	limit, err := vulnscanLimit(cmd)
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
	resp, _, err := c.API.VulnscanAPI.ApiV1VulnscanCompareBaseScanIdCompareScanIdGet(c.Ctx, baseID, compareID).Execute()
	if err != nil {
		return fmt.Errorf("failed to compare vulnerability scans: %w", err)
	}
	if !resp.Success {
		return fmt.Errorf("failed to compare vulnerability scans: API returned success=false")
	}
	comparison := resp.Data.Comparison
	base, compare := comparison.BaseScan.Get(), comparison.CompareScan.Get()
	if base == nil || compare == nil {
		return fmt.Errorf("failed to compare vulnerability scans: API returned no scans")
	}
	newFindings := vulnscanFindingsOf(comparison.NewVulnerabilities)
	fixedFindings := vulnscanFindingsOf(comparison.FixedVulnerabilities)
	result := struct {
		BaseScan         vulnscanScan      `json:"base_scan"`
		CompareScan      vulnscanScan      `json:"compare_scan"`
		SameScope        bool              `json:"same_scope"`
		ScannerDBDiffers bool              `json:"scanner_db_differs"`
		BaseOnlyImages   []string          `json:"base_only_images"`
		CompareOnly      []string          `json:"compare_only_images"`
		NewCount         int               `json:"new_count"`
		FixedCount       int               `json:"fixed_count"`
		UnchangedCount   int32             `json:"unchanged_count"`
		New              []vulnscanFinding `json:"new"`
		Fixed            []vulnscanFinding `json:"fixed"`
	}{
		vulnscanScanOf(*base), vulnscanScanOf(*compare), comparison.SameScope, comparison.ScannerDbDiffers,
		nonNilStrings(comparison.BaseOnlyImages), nonNilStrings(comparison.CompareOnlyImages),
		len(newFindings), len(fixedFindings), comparison.UnchangedCount,
		newFindings[:min(limit, len(newFindings))], fixedFindings[:min(limit, len(fixedFindings))],
	}
	printer := output.NewWithColour(format, output.ColourSupported(flagNoColour))
	if format == output.FormatJSON {
		return printer.Print(os.Stdout, result)
	}
	fmt.Fprintf(os.Stdout, "Scan %d compared with scan %d: %d new, %d fixed, %d unchanged\n", compareID, baseID, result.NewCount, result.FixedCount, result.UnchangedCount)
	if !result.SameScope {
		fmt.Fprintln(os.Stdout, "The scans covered different images.")
	}
	if result.ScannerDBDiffers {
		fmt.Fprintln(os.Stdout, "The scanner database changed between the scans.")
	}
	for _, section := range []struct {
		title    string
		findings []vulnscanFinding
		total    int
	}{{"New", result.New, result.NewCount}, {"Fixed", result.Fixed, result.FixedCount}} {
		if section.total == 0 {
			continue
		}
		fmt.Fprintf(os.Stdout, "\n%s (showing %d of %d)\n", section.title, len(section.findings), section.total)
		if err := printer.Print(os.Stdout, vulnscanFindingTable(section.findings)); err != nil {
			return err
		}
	}
	return nil
}

func nonNilStrings(values []string) []string {
	if values == nil {
		return []string{}
	}
	return values
}

func runVulnscanStart(cmd *cobra.Command, _ []string) error {
	serverID, err := getServerID(cmd)
	if err != nil {
		return err
	}
	stackName := getStackName(cmd)
	if stackName == "" {
		return fmt.Errorf("stack name must not be empty")
	}
	services, _ := cmd.Flags().GetStringSlice("services")
	for _, service := range services {
		if service == "" {
			return fmt.Errorf("service names must not be empty")
		}
	}
	format, err := getOutputFormat()
	if err != nil {
		return err
	}
	c, err := newClient(cmd)
	if err != nil {
		return err
	}
	request := c.API.VulnscanAPI.ApiV1ServersServeridStacksStacknameVulnscanPost(c.Ctx, serverID, stackName).
		StartScanRequest(berth.StartScanRequest{Services: services})
	resp, _, err := request.Execute()
	if err != nil {
		return fmt.Errorf("failed to start vulnerability scan: %w", err)
	}
	if !resp.Success {
		return fmt.Errorf("failed to start vulnerability scan: API returned success=false")
	}
	scan := vulnscanScanOf(resp.Data.Scan)
	printer := output.NewWithColour(format, output.ColourSupported(flagNoColour))
	if format == output.FormatJSON {
		return printer.Print(os.Stdout, scan)
	}
	_, err = fmt.Fprintf(os.Stdout, "Started vulnerability scan %d (%s) of %s on server %d\n", scan.ID, scan.Status, scan.Stack, scan.ServerID)
	return err
}
