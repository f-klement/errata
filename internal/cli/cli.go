// Package cli turns arguments into a run and a run into an exit code. It holds
// no domain logic: it parses flags, wires config, engine and reporter
// together, and maps the outcome to the exit codes below.
package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime/debug"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/f-klement/errata/internal/check"
	"github.com/f-klement/errata/internal/config"
	"github.com/f-klement/errata/internal/engine"
	"github.com/f-klement/errata/internal/provider"
	"github.com/f-klement/errata/internal/report"
)

// Exit codes. CI reads only these, so they are part of the public contract.
const (
	ExitOK     = 0 // every check that ran found its claim true
	ExitErrata = 1 // at least one erratum or unknown, a skip under --fail-on-skip, or a pending rule under --fail-on-pending
	ExitUsage  = 2 // bad flags, a config that does not load, or an --output file errata cannot write
)

// Version is set at build time with -ldflags "-X .../cli.Version=v0.1.0".
var Version = "dev"

// errErrata marks a run that completed and failed on an erratum, an
// unknown, a skip under --fail-on-skip or a pending rule under
// --fail-on-pending, so Execute can tell it apart from a usage error.
var errErrata = errors.New("errata found")

// Execute runs the CLI with args and returns the process exit code. It takes
// its streams as arguments so tests drive it without a subprocess.
func Execute(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	return execute(ctx, args, stdout, stderr, config.Load)
}

// loader reads the config at path under root, as config.Load does.
type loader func(ctx context.Context, root, path string) (config.Config, error)

// execute is Execute with the loader as an argument. The testscripts pass
// one that wraps config.Load, to run a reader that the extract package does
// not have yet, such as one that marks a value not literal.
func execute(ctx context.Context, args []string, stdout, stderr io.Writer, load loader) int {
	root := newRoot(load, stdout, stderr)
	root.Annotations = map[string]string{"reference": referenceURL(resolveVersion(Version, debug.ReadBuildInfo))}
	root.SetArgs(args)

	err := root.ExecuteContext(ctx)
	switch {
	case err == nil:
		return ExitOK
	case errors.Is(err, errErrata):
		return ExitErrata
	default:
		// A load error can quote the config file, such as a CEL or a regular
		// expression, so it reaches the terminal through the text output's
		// escapes.
		fmt.Fprintln(stderr, "errata:", report.QuoteControls(err.Error()))
		return ExitUsage
	}
}

// newRoot is errata's command tree, writing to stdout and stderr. It adds
// the help and completion commands, which cobra would add only when it
// runs, so the help, docs/cli.md and the tests see the tree a user does.
// They come after SetOut: a completion command keeps the stream it is made
// with.
func newRoot(load loader, stdout, stderr io.Writer) *cobra.Command {
	root := &cobra.Command{
		Use:           "errata",
		Short:         "Check the claims a repository makes about itself",
		Long:          rootLong,
		Example:       rootExample,
		SilenceUsage:  true,
		SilenceErrors: true,
		Version:       resolveVersion(Version, debug.ReadBuildInfo),
	}
	// errata --version prints what errata version prints. The flag is
	// declared here so that cobra adds no -v.
	root.Flags().Bool("version", false, "print the errata version, as errata version does")
	root.SetVersionTemplate("{{.Version}}\n")
	root.SetOut(stdout)
	root.SetErr(stderr)
	root.AddCommand(newCheckCmd(load), newListCmd(load), newPluginCmd(), newVersionCmd())
	root.InitDefaultHelpCmd()
	root.InitDefaultCompletionCmd()
	documentBuiltIns(root)
	plainBools(root)
	root.SetHelpTemplate(root.HelpTemplate() + helpFooter)
	root.SetUsageTemplate(wrapFlags(root.UsageTemplate()))
	return root
}

func newVersionCmd() *cobra.Command {
	return &cobra.Command{
		Use:     "version",
		Short:   "Print the errata version",
		Long:    versionLong,
		Example: versionExample,
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			_, err := fmt.Fprintln(cmd.OutOrStdout(), resolveVersion(Version, debug.ReadBuildInfo))
			return err
		},
	}
}

// resolveVersion prefers the version a release build stamps with -ldflags.
// `go install module@vX.Y.Z` stamps nothing, but Go records the module
// version in the binary, so that is the fallback; a local build records
// "(devel)" and stays "dev".
func resolveVersion(stamped string, buildInfo func() (*debug.BuildInfo, bool)) string {
	if stamped != "dev" {
		return stamped
	}
	if info, ok := buildInfo(); ok && info != nil && info.Main.Version != "" && info.Main.Version != "(devel)" {
		return info.Main.Version
	}
	return stamped
}

// configFlags are the flags that say which config a command loads. check
// and list declare them with one function and load with loadConfig, so the
// two read one config the same way.
type configFlags struct {
	repoRoot   string
	configPath string
}

func (f *configFlags) add(cmd *cobra.Command) {
	cmd.Flags().StringVar(&f.repoRoot, "root", ".", "the repository root `DIR`")
	cmd.Flags().StringVarP(&f.configPath, "config", "c", "", "the config `FILE` (default <root>/"+config.DefaultFile+")")
}

// file is the config file the flags name: --config, or errata.yaml in the
// absolute root.
func (f configFlags) file(absRoot string) string {
	if f.configPath == "" {
		return filepath.Join(absRoot, config.DefaultFile)
	}
	return f.configPath
}

// loadConfig is the one way a command reads its config: check runs the checks
// it returns, and list prints them. It returns the absolute root as well,
// which check runs the checks from. A config that does not load is an error
// that names the file, which Execute prints and exits 2 on; a config whose
// required list and checks differ is one, so check runs nothing.
func loadConfig(ctx context.Context, load loader, f configFlags) (string, config.Config, error) {
	absRoot, err := filepath.Abs(f.repoRoot)
	if err != nil {
		return "", config.Config{}, err
	}
	path := f.file(absRoot)
	cfg, err := load(ctx, absRoot, path)
	if err != nil {
		return "", config.Config{}, fmt.Errorf("load %s: %w", path, err)
	}
	return absRoot, cfg, nil
}

// loaded is a config loadConfig read, from the absolute root, and the
// checks of it a selection chose and left out.
type loaded struct {
	root                string
	cfg                 config.Config
	checks, notSelected []check.Check
}

// loadChosen is loadConfig, then s's choice of the config's checks. A
// selection that chooses nothing is an error, as a config that does not
// load is, so check and list exit 2 on it before anything runs.
func loadChosen(ctx context.Context, load loader, f configFlags, s selection) (loaded, error) {
	root, cfg, err := loadConfig(ctx, load, f)
	if err != nil {
		return loaded{}, err
	}
	in, out, err := s.chosen(cfg.Checks)
	if err != nil {
		return loaded{}, err
	}
	return loaded{root: root, cfg: cfg, checks: in, notSelected: out}, nil
}

func newCheckCmd(load loader) *cobra.Command {
	var (
		flags         configFlags
		format        string
		outputs       []string
		failOnSkip    bool
		failOnPending bool
		allValues     bool
		base          string
		waitFor       wait
		chosen        selection
	)
	cmd := &cobra.Command{
		Use:     "check",
		Short:   "Run the checks in errata.yaml and print the errata",
		Long:    checkLong(),
		Example: checkExample,
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			newReporter, ok := report.Formats[format]
			if !ok {
				return fmt.Errorf("unknown --format %q, want one of %s", format, strings.Join(report.FormatNames(), ", "))
			}
			version := resolveVersion(Version, debug.ReadBuildInfo)
			outs, err := parseOutputs(outputs)
			if err != nil {
				return err
			}
			l, err := loadChosen(cmd.Context(), load, flags, chosen)
			if err != nil {
				return err
			}
			absRoot, cfg := l.root, l.cfg
			pending, err := prepareOutputs(outs, flags.file(absRoot))
			if err != nil {
				return err
			}
			defer discardOutputs(pending)

			commit, err := diffBase(cmd.Context(), absRoot, base, os.LookupEnv, cmd.ErrOrStderr())
			if err != nil {
				return err
			}
			e := newEngine(absRoot, cfg.Providers, fails{skips: failOnSkip, pending: failOnPending}, commit)
			run := runContext(cmd.Context(), allValues, cfg.FluxSubstitutes)
			rep := awaitReconcilers(run, e, e.Execute(run, l.checks), time.Duration(waitFor), cmd.ErrOrStderr())
			rep.Selection, rep.NotSelected = chosen.String(), l.notSelected
			var errs []error
			if err := newReporter(version).Write(cmd.OutOrStdout(), rep); err != nil {
				errs = append(errs, err)
			}
			errs = append(errs, commitOutputs(pending, rep, version)...)
			if err := joinErrors(errs); err != nil {
				return err
			}
			if rep.Failed() {
				return errErrata
			}
			return nil
		},
	}
	flags.add(cmd)
	cmd.Flags().StringVarP(&format, "format", "f", "text", "the `NAME` of the format on stdout: "+strings.Join(report.FormatNames(), ", "))
	cmd.Flags().StringArrayVarP(&outputs, "output", "o", nil, "also write the report in FORMAT to the file PATH, as `FORMAT=PATH`; repeatable")
	cmd.Flags().BoolVar(&failOnSkip, "fail-on-skip", false, "exit 1 when a check was skipped, as on an unknown")
	cmd.Flags().BoolVar(&failOnPending, "fail-on-pending", false, "exit 1 when a live rule is pending, as on an unknown")
	cmd.Flags().BoolVar(&allValues, "all-values", false, "a false assert prints every value its rule read, not only those its all found false")
	cmd.Flags().StringVar(&base, "base", "", "the `REV` the change starts from, the diff base (default detected in CI)")
	cmd.Flags().Var(&waitFor, "wait-for-reconciler", "read pending live rules again for up to `DURATION` until the reconciler settles them")
	chosen.add(cmd, "run", ", with its witnesses")
	return cmd
}

// wait is the value of --wait-for-reconciler: a duration, such as 5m, that
// is not negative. A negative one is refused as the flag is parsed, which
// exits 2 before any check runs.
type wait time.Duration

func (w *wait) String() string { return time.Duration(*w).String() }

func (w *wait) Type() string { return "duration" }

func (w *wait) Set(s string) error {
	d, err := time.ParseDuration(s)
	switch {
	case err != nil:
		return err
	case d < 0:
		return errors.New("a wait cannot be negative; 0s, the default, reads once")
	}
	*w = wait(d)
	return nil
}

// pollEvery is how often errata check --wait-for-reconciler reads the
// pending rules again. Argo CD's own refresh is minutes apart unless a
// webhook starts it, and each read is a request to the cluster per
// pending rule.
const pollEvery = 10 * time.Second

// awaitReconcilers is rep, the report of errata check's run by e, once
// the rules it holds awaiting a reconciler, pending or unknown until one
// compares the checked commit, have been read again every pollEvery for
// up to bound (engine.Wait), with what it waits on printed to w: the
// interval and the bound once, and each reconciler it waits on with the
// checked commit, once. A bound of 0, --wait-for-reconciler's default, or
// a report with no such rule, waits for nothing and prints nothing.
func awaitReconcilers(ctx context.Context, e *engine.Engine, rep check.Report, bound time.Duration, w io.Writer) check.Report {
	awaiting := len(rep.Awaiting())
	if bound == 0 || awaiting == 0 {
		return rep
	}
	counts := fmt.Sprintf("pending rules: %d", len(rep.Pending()))
	if unknown := awaiting - len(rep.Pending()); unknown > 0 {
		counts += fmt.Sprintf("; rules unknown until a reconciler compares the checked commit: %d", unknown)
	}
	fmt.Fprintf(w, "errata: %s; reading them again every %s for up to %s\n", counts, pollEvery, bound)
	ticker := time.NewTicker(pollEvery)
	defer ticker.Stop()
	timer := time.NewTimer(bound)
	defer timer.Stop()
	return e.Wait(ctx, rep, engine.Waiting{Ticks: ticker.C, Bound: timer.C, Awaiting: printAwaited(w)})
}

// printAwaited prints to w each reconciler the wait waits on, with the
// checked commit.
func printAwaited(w io.Writer) func(check.Awaited) {
	return func(a check.Awaited) {
		fmt.Fprintf(w, "errata: waiting on %s for the checked commit %s\n", report.QuoteControls(a.Reconciler), a.Commit)
	}
}

// fails is what errata check's flags make fail the run beside an erratum
// and an unknown: skips is --fail-on-skip, pending --fail-on-pending.
type fails struct{ skips, pending bool }

// newEngine is the engine of errata check's run in root over the config's
// providers: f is what the flags make fail it, and base the commit
// diffBase took, "" for none.
func newEngine(root string, providers []provider.Provider, f fails, base string) *engine.Engine {
	e := engine.New(root, providers)
	e.SkipsFail, e.PendingFails = f.skips, f.pending
	e.Base = base
	return e
}

// runContext is ctx for errata check's run, with check.WithAllValues when
// --all-values is set, and check.WithFluxSubstitutes when the config sets
// flux.substitutes.
func runContext(ctx context.Context, allValues, fluxSubstitutes bool) context.Context {
	if allValues {
		ctx = check.WithAllValues(ctx)
	}
	if fluxSubstitutes {
		ctx = check.WithFluxSubstitutes(ctx)
	}
	return ctx
}

func newListCmd(load loader) *cobra.Command {
	var (
		flags  configFlags
		format string
		chosen selection
	)
	cmd := &cobra.Command{
		Use:     "list",
		Short:   "Print the checks errata.yaml holds, as errata check loads them",
		Long:    listLong(),
		Example: listExample,
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			lister, ok := report.ListFormats[format]
			if !ok {
				return fmt.Errorf("unknown --format %q, want one of %s", format, strings.Join(report.ListFormatNames(), ", "))
			}
			l, err := loadChosen(cmd.Context(), load, flags, chosen)
			if err != nil {
				return err
			}
			return lister.WriteList(cmd.OutOrStdout(), report.Listing{Checks: l.checks, Required: requiredOf(l.cfg.Required, l.checks),
				Selection: chosen.String(), NotSelected: l.notSelected})
		},
	}
	flags.add(cmd)
	cmd.Flags().StringVarP(&format, "format", "f", "text", "the `NAME` of the format on stdout: "+strings.Join(report.ListFormatNames(), ", "))
	chosen.add(cmd, "list", "")
	return cmd
}
