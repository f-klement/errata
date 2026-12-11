package cli

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"

	"github.com/f-klement/errata/internal/config"
	"github.com/f-klement/errata/internal/plugin"
	"github.com/f-klement/errata/internal/plugin/install"
)

// SourceEnv is the variable that sets the plugin source when --source is
// not given (ADR 0021).
const SourceEnv = plugin.SourceEnv

func newPluginCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:     "plugin",
		Short:   "Install the plugins errata.lock pins",
		Long:    pluginLong,
		Example: pluginExample,
		Args:    cobra.NoArgs,
	}
	cmd.AddCommand(newPluginInstallCmd(), newPluginRecordCmd(), newPluginSudoCmd())
	return cmd
}

func newPluginSudoCmd() *cobra.Command {
	var f sudoFlags
	cmd := &cobra.Command{
		Use:     "sudo",
		Short:   "Record in errata.lock the paths the config reads as root",
		Long:    pluginSudoLong,
		Example: pluginSudoExample,
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return recordSudo(f, cmd)
		},
	}
	fl := cmd.Flags()
	fl.StringVar(&f.root, "root", ".", "the repository root `DIR`")
	fl.StringArrayVarP(&f.configs, "config", "c", nil, "a config `FILE`, once for each config errata runs over; with none, <root>/"+config.DefaultFile)
	fl.BoolVar(&f.check, "check", false, "change nothing, and exit 1 naming each difference when the lock does not record exactly the configs' paths")
	return cmd
}

// sudoFlags are the flags of errata plugin sudo.
type sudoFlags struct {
	root    string
	configs []string
	check   bool
}

// recordSudo is errata plugin sudo: it sets the paths errata.lock in root
// records for each plugin's reads as root to those each plugin declares
// the configs' live entries read as root, all the configs together
// (rootReads), writes the lock when that changes it, and prints each path
// it recorded or dropped. With --check it writes nothing, and fails naming
// each difference instead.
func recordSudo(f sudoFlags, cmd *cobra.Command) error {
	paths, err := rootReads(cmd.Context(), f)
	if err != nil {
		return err
	}
	lock, err := plugin.ReadLock(f.root)
	if err != nil {
		return err
	}
	if f.check {
		return checkSudo(lock, paths, cmd)
	}
	said, err := lock.RecordSudo(paths)
	if err != nil {
		return err
	}
	out := cmd.OutOrStdout()
	if len(said) == 0 {
		_, err := fmt.Fprintln(out, sudoAgrees)
		return err
	}
	if err := plugin.WriteLock(f.root, lock); err != nil {
		return err
	}
	_, err = fmt.Fprintln(out, strings.Join(said, "\n"))
	return err
}

// sudoAgrees is what errata plugin sudo says of a lock that records
// exactly the configs' paths.
const sudoAgrees = plugin.LockFile + " records every path the configs read as root, and no other"

// checkSudo is errata plugin sudo --check: it says each difference
// between lock and paths and fails with errErrata when there is one,
// so a CI job that runs it fails on a lock that drifted from the config
// in either direction.
func checkSudo(lock plugin.Lock, paths map[string][]string, cmd *cobra.Command) error {
	said, err := lock.CheckSudo(paths)
	if err != nil {
		return err
	}
	if len(said) == 0 {
		_, err := fmt.Fprintln(cmd.OutOrStdout(), sudoAgrees)
		return err
	}
	if _, err := fmt.Fprintln(cmd.OutOrStdout(), strings.Join(said, "\n")+"\nerrata plugin sudo records the configs' paths; commit the lock it writes"); err != nil {
		return err
	}
	return errErrata
}

// rootReads are the paths every config of f reads as root, by provider,
// all of them together (config.RootReads): the config at <root>/errata.yaml
// when f names none.
func rootReads(ctx context.Context, f sudoFlags) (map[string][]string, error) {
	configs := f.configs
	if len(configs) == 0 {
		configs = []string{filepath.Join(f.root, config.DefaultFile)}
	}
	paths := map[string][]string{}
	for _, c := range configs {
		some, err := config.RootReads(ctx, f.root, c)
		if err != nil {
			return nil, err
		}
		for name, p := range some {
			paths[name] = append(paths[name], p...)
		}
	}
	return paths, nil
}

// installFlags are the flags of errata plugin install.
type installFlags struct {
	root string
	req  install.Request
}

func newPluginInstallCmd() *cobra.Command {
	var f installFlags
	cmd := &cobra.Command{
		Use:     "install [<name>[@<version>]...]",
		Short:   "Install plugins into the cache and pin them in errata.lock",
		Long:    pluginInstallLong,
		Example: pluginInstallExample,
		RunE: func(cmd *cobra.Command, args []string) error {
			in, err := installer(f.root, cmd)
			if err != nil {
				return err
			}
			req := f.req
			req.Plugins = args
			if req.Source == "" && req.File == "" && req.URL == "" {
				req.Source, req.SourceFrom = os.Getenv(SourceEnv), SourceEnv
			}
			return in.Install(cmd.Context(), req)
		},
	}
	fl := cmd.Flags()
	fl.StringVar(&f.root, "root", ".", "the repository root `DIR`")
	fl.StringVar(&f.req.Source, "source", "", "a mirror of errata's releases, as an https or file `URL` (default $"+SourceEnv+", else errata's releases)")
	fl.BoolVar(&f.req.TrustSource, "trust-source", false, "pin a version the lock does not pin yet through the mirror")
	fl.BoolVar(&f.req.Vendor, "vendor", false, "also write every platform's build into .errata/plugins")
	fl.StringVar(&f.req.File, "file", "", "install the build at `PATH`, pinned as a file")
	fl.StringVar(&f.req.URL, "url", "", "install the build at the https `URL`, checked against --sha256")
	fl.StringVar(&f.req.SHA256, "sha256", "", "the sha256 of the build at --url, as 64 `HEX` digits")
	fl.StringVar(&f.req.Platform, "platform", "", "the platform `OS/ARCH` the build at --url is for (default the platform errata runs on)")
	fl.BoolVar(&f.req.Replace, "replace", false, "let --file or --url take the place of a release the lock pins")
	return cmd
}

// installer is the Installer of errata plugin install in the repository at
// root, printing to cmd's stdout.
func installer(root string, cmd *cobra.Command) (*install.Installer, error) {
	absRoot, err := filepath.Abs(root)
	if err != nil {
		return nil, err
	}
	cache, err := os.UserCacheDir()
	if err != nil {
		return nil, err
	}
	return &install.Installer{
		Root:     absRoot,
		Cache:    cache,
		Token:    os.Getenv(plugin.TokenEnv),
		Builtin:  config.Keys(),
		Platform: plugin.Platform(),
		Out:      cmd.OutOrStdout(),
	}, nil
}
