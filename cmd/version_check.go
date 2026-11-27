package cmd

import (
	"fmt"
	"os"
	"regexp"
	"runtime/debug"

	"github.com/Tech-Arch1tect/berth-cli/pkg/client"
	"github.com/Tech-Arch1tect/berth-cli/pkg/config"
)

const apiClientModule = "github.com/tech-arch1tect/berth-go-api-client"

var releasedVersion = regexp.MustCompile(`^v\d+\.\d+\.\d+$`)

var flagIgnoreVersionMismatch bool

func init() {
	rootCmd.PersistentFlags().BoolVar(&flagIgnoreVersionMismatch, "ignore-version-mismatch", false, "Run even when the server's berth version differs from the one this CLI was built for")
}

func builtForVersion() string {
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return ""
	}
	for _, dep := range info.Deps {
		if dep.Path == apiClientModule {
			if dep.Replace != nil {
				return ""
			}
			return dep.Version
		}
	}
	return ""
}

func compareServerVersion(builtFor, server string) (warning string, err error) {
	if !releasedVersion.MatchString(builtFor) || !releasedVersion.MatchString(server) {
		return fmt.Sprintf("cannot check compatibility: berth-cli was built for berth %s and the server reports %s", versionOrUnknown(builtFor), versionOrUnknown(server)), nil
	}
	if builtFor != server {
		return "", fmt.Errorf("berth-cli was built for berth %s but the server runs %s; use a berth-cli built for %s, or pass --ignore-version-mismatch", builtFor, server, server)
	}
	return "", nil
}

func versionOrUnknown(version string) string {
	if version == "" {
		return "unknown"
	}
	return version
}

func newCheckedClient(cfg *config.Config) (*client.Client, error) {
	c := client.New(cfg)
	if flagIgnoreVersionMismatch {
		return c, nil
	}
	resp, _, err := c.API.SystemAPI.ApiV1VersionGet(c.Ctx).Execute()
	if err != nil {
		return nil, fmt.Errorf("failed to read the server version: %w", err)
	}
	warning, err := compareServerVersion(builtForVersion(), resp.Data.Version)
	if err != nil {
		return nil, err
	}
	if warning != "" {
		fmt.Fprintln(os.Stderr, "Warning: "+warning)
	}
	return c, nil
}
