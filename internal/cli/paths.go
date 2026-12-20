package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/spf13/cobra"
	launch "sidravia/internal/background/launch"
	"sidravia/internal/background/logdirectory"
	"sidravia/internal/installation/layout"
)

type location struct {
	Key       string `json:"key"`
	Path      string `json:"path"`
	Directory bool   `json:"directory"`
	Protected bool   `json:"protected"`
}

func locations(all bool) ([]location, error) {
	ns, err := layout.NewNamespace(os.Getenv(launch.EnvNamespace))
	if err != nil {
		return nil, err
	}
	exe, err := os.Executable()
	if err != nil {
		return nil, err
	}
	l, facts, err := layout.ResolveTargetInstallation(filepath.Dir(exe), ns)
	if err != nil {
		return nil, err
	}
	updates, err := layout.UpdateCacheRoot()
	if err != nil {
		return nil, err
	}
	service, err := facts.UsesMachineService()
	if err != nil {
		return nil, err
	}
	return fileLocations(l, facts, updates, all, service && ns.IsProduction()), nil
}

func fileLocations(l layout.Layout, facts layout.Installation, updates string, all, service bool) []location {
	preferences := filepath.Join(filepath.Dir(l.ConfigurationsPath), layout.PreferencesFileName)

	if service {
		l = serviceLocations(l)
	}
	items := []location{}
	add := func(key, path string, dir, restricted bool) {
		if path != "" && filepath.IsAbs(path) {
			items = append(items, location{key, path, dir, restricted})
		}
	}
	add("configurations", l.ConfigurationsPath, false, service)
	if facts.Profile != "core" {
		add("preferences", preferences, false, false)
	}
	if l.RuntimeInfoPath != "" {
		add("runtime", filepath.Dir(l.RuntimeInfoPath), true, service)
		if all {
			add("registration", l.RuntimeInfoPath, false, service)
		}
	}
	if l.DaemonLogPath != "" {
		add("logs", filepath.Dir(l.DaemonLogPath), true, false)
	}
	add("updates", updates, true, false)
	if facts.IsPerUserMSI() {
		add("maintenance", filepath.Join(filepath.Dir(updates), "maintenance", "msi"), true, false)
	}
	if all {
		add("candidates", filepath.Join(updates, "candidates"), true, false)
		add("github", filepath.Join(updates, "github"), true, false)
		if facts.IsPerUserMSI() {
			add("operations", filepath.Join(updates, "msi", "operations"), true, false)
			add("msi-recovery", filepath.Join(updates, "msi", "recovery"), true, false)
		}
	}
	add("installation", l.ExecutableDirectory, true, false)
	add("profiles", l.InstitutionProfilesDirectory, true, false)
	if all {
		add("layout", filepath.Join(l.ExecutableDirectory, layout.DescriptionName), false, false)
		if facts.IsPerUserMSI() {
			add("recovery", l.SessionRecoveryPath(), false, false)
			add("previous-recovery", l.PreviousSessionRecoveryPath(), false, false)
		}
		if l.ConfigurationsPath != "" {
			add("previous-configurations", l.PreviousCatalog(service), false, service)
		}
		if facts.Profile != "core" {
			add("previous-preferences", filepath.Join(filepath.Dir(preferences), layout.PreviousPreferencesFileName), false, false)
		}
	}
	if !all {
		for _, entry := range []location{{"previous-configurations", l.PreviousCatalog(service), false, false}, {"previous-preferences", filepath.Join(filepath.Dir(preferences), layout.PreviousPreferencesFileName), false, false}} {
			if entry.Key == "previous-configurations" && service {
				continue
			}
			if entry.Key == "previous-preferences" && facts.Profile == "core" {
				continue
			}
			if st, err := os.Lstat(entry.Path); err == nil && st.Mode().IsRegular() {
				items = append(items, entry)
			}
		}
	}
	return items
}
func newPathsCommand(out io.Writer) *cobra.Command {
	var all, asJSON bool
	cmd := &cobra.Command{Use: "paths [name]", Args: cobra.MaximumNArgs(1), RunE: func(_ *cobra.Command, args []string) error {
		items, err := locations(all)
		if err != nil {
			return wrapCommandOperation(errors.New("无法确定当前安装的文件位置"))
		}
		return writeLocations(out, items, args, asJSON)
	}}
	cmd.Flags().BoolVar(&all, "all", false, "包含运行记录和兼容路径")
	cmd.Flags().BoolVar(&asJSON, "json", false, "输出 JSON")
	return cmd
}
func writeLocations(out io.Writer, items []location, args []string, asJSON bool) error {
	if len(args) == 1 {
		for _, item := range items {
			if args[0] == item.Key {
				if asJSON {
					return json.NewEncoder(out).Encode(item)
				}
				_, err := fmt.Fprintln(out, item.Path)
				return err
			}
		}
		return errCommandUsage
	}
	if asJSON {
		return json.NewEncoder(out).Encode(items)
	}
	for _, item := range items {
		if _, err := fmt.Fprintf(out, "%-24s %s\n", item.Key, item.Path); err != nil {
			return err
		}
	}
	return nil
}
func newOpenLocationCommand() *cobra.Command {
	return &cobra.Command{Use: "open-location name", Hidden: true, Args: cobra.ExactArgs(1), RunE: func(_ *cobra.Command, args []string) error {
		items, err := locations(false)
		if err == nil {
			for _, item := range items {
				if item.Key != args[0] || item.Protected {
					continue
				}
				dir := item.Path
				if !item.Directory {
					dir = filepath.Dir(dir)
				}
				return wrapCommandOperation(logdirectory.OpenDirectory(dir))
			}
		}
		return errCommandUsage
	}}
}
