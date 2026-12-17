package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/spf13/cobra"

	"github.com/f-klement/errata/internal/check"
	"github.com/f-klement/errata/internal/config"
	"github.com/f-klement/errata/internal/engine"
	"github.com/f-klement/errata/internal/provider"
)

// recordFlags are the flags of errata plugin record.
type recordFlags struct {
	config  configFlags
	witness string
}

func newPluginRecordCmd() *cobra.Command {
	var f recordFlags
	cmd := &cobra.Command{
		Use:     "record <check-id> --witness <name>",
		Short:   "Record a live rule's replies into the fixture of a witness",
		Long:    pluginRecordLong,
		Example: pluginRecordExample,
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return recordWitness(cmd.Context(), f, args[0], cmd.OutOrStdout())
		},
	}
	f.config.add(cmd)
	cmd.Flags().StringVar(&f.witness, "witness", "", "the `NAME` of the witness whose fixture, .errata/witness/NAME, takes the replies")
	return cmd
}

// recordWitness is errata plugin record: it runs the live rule id of the
// config f names once, with a recorder, and writes the reply each live
// entry read into the fixture of the witness f names (writeReplies), so a
// user plants a break in a reply as the provider writes it rather than
// writing its layout by hand (ADR 0037). A rule that is skipped or unknown
// on the live system records nothing, since its replies are not all
// there: a fixture of some entries would make the witness unknown.
func recordWitness(ctx context.Context, f recordFlags, id string, out io.Writer) error {
	if !check.ValidID(f.witness) {
		return fmt.Errorf("--witness %q: name the witness, lower-case words joined by single hyphens, the name of a directory in %s", f.witness, check.WitnessDir)
	}
	root, cfg, err := loadConfig(ctx, config.Load, f.config)
	if err != nil {
		return err
	}
	c, err := liveRule(cfg.Checks, id)
	if err != nil {
		return err
	}
	replies, verdict, err := recordRun(ctx, root, cfg.Providers, c)
	if err != nil {
		return err
	}
	written, err := writeReplies(root, f.witness, replies)
	if err != nil {
		return err
	}
	return printRecorded(out, c, f.witness, verdict, written)
}

// recordRun runs c, a live rule, once at root with a recorder in its
// context, and returns the replies its live entries read and its verdict;
// it fails, recording nothing, when c's provider errata cannot run or
// does not reach, and when c is skipped or unknown.
func recordRun(ctx context.Context, root string, ps []provider.Provider, c check.Check) ([]check.Recorded, check.Verdict, error) {
	gap, fault := provider.Reach(ps, c.Providers, c.Scope)
	switch {
	case fault != nil:
		return nil, "", fmt.Errorf("errata cannot run a provider %s names: %w", c.ID, fault)
	case gap != "":
		return nil, "", fmt.Errorf("%s reads no live system here, so there is no reply to record: %s", c.ID, gap)
	}
	rec := &check.Recorder{}
	res := engine.Dispatch(check.WithRecorder(check.WithRun(ctx), rec), root, c)
	switch {
	case res.Gap != "":
		return nil, "", fmt.Errorf("%s was skipped, so errata records nothing: %s", c.ID, res.Gap)
	case res.Verdict == check.VerdictUnknown:
		return nil, "", fmt.Errorf("%s is unknown on the live system, so errata records nothing: %s", c.ID, res.Message)
	}
	return rec.Replies(), res.Verdict, nil
}

// liveRule is the check id of checks, refused unless it is a rule of scope
// live: only a live entry reads a reply a fixture can record.
func liveRule(checks []check.Check, id string) (check.Check, error) {
	i := slices.IndexFunc(checks, func(c check.Check) bool { return c.ID == id })
	if i < 0 {
		return check.Check{}, fmt.Errorf("the config holds no check %q", id)
	}
	c := checks[i]
	if _, rule := c.Kind.(*check.Rule); !rule || c.Scope != check.ScopeLive {
		return check.Check{}, fmt.Errorf("%s is no rule of scope live, so it reads no reply to record; a witness of a repo check holds the repository's files, which you copy", id)
	}
	return c, nil
}

// writeReplies writes replies into the fixture of the witness name below
// root, each entry's below check.ReplyDir, or as its check.NoFile for a
// reply of no file, and each host's of an entry with hosts below the
// host's directory there (check.Recorded.Dir), and returns the paths it
// wrote, relative to root. It takes the place of what the fixture recorded
// for those entries before, each entry's directory cleared once, before
// any is written, so one host's reply never removes another's; it leaves
// every other file of the fixture. Every reply's path and host, and every
// directory on the way to each entry's, is checked before anything is
// removed or written: a symlink there is refused (noLinkOnTheWay), and
// every write goes through root opened as an os.Root, so neither a reply's
// path, a host, nor a symlink in the repository writes outside the
// fixture.
func writeReplies(root, name string, replies []check.Recorded) ([]string, error) {
	if err := checkReplyPaths(replies); err != nil {
		return nil, err
	}
	dirs, entries, err := replyDirs(name, replies)
	if err != nil {
		return nil, err
	}
	repo, err := os.OpenRoot(root)
	if err != nil {
		return nil, err
	}
	defer repo.Close()
	if err := clearEntries(repo, entries); err != nil {
		return nil, err
	}
	var written []string
	for i, r := range replies {
		paths, err := writeReply(repo, dirs[i], r.Files)
		if err != nil {
			return nil, err
		}
		written = append(written, paths...)
	}
	return written, nil
}

// clearEntries removes what the fixture recorded for each of entries, the
// entries' directories in repo, once none of them is reached through a
// symlink (noLinkOnTheWay): an entry's directory is cleared once, before
// any reply is written, so one host's reply never removes another's.
func clearEntries(repo *os.Root, entries []string) error {
	for _, dir := range entries {
		if err := noLinkOnTheWay(repo, dir); err != nil {
			return err
		}
	}
	for _, dir := range entries {
		if err := clearReply(repo, dir); err != nil {
			return err
		}
	}
	return nil
}

// replyDirs is the directory of each of replies below root, and each
// entry's directory once, in the order first met. The hosts of one entry
// are held to check.HostDirs together, so no two share a directory.
func replyDirs(name string, replies []check.Recorded) (dirs, entries []string, err error) {
	hosts := map[string][]string{}
	dirs = make([]string, len(replies))
	for i, r := range replies {
		dir, err := r.Dir()
		if err != nil {
			return nil, nil, fmt.Errorf("the reply of entry %q on host %q has no directory of its own: %w; errata records nothing", r.Entry, r.Host, err)
		}
		dirs[i] = path.Join(check.Fixture(name), dir)
		entry := path.Join(check.Fixture(name), check.ReplyDir(r.Provider, r.Entry))
		if !slices.Contains(entries, entry) {
			entries = append(entries, entry)
		}
		if r.OnHost {
			hosts[entry] = append(hosts[entry], r.Host)
		}
	}
	for _, entry := range entries {
		if _, err := check.HostDirs(hosts[entry]); err != nil {
			return nil, nil, fmt.Errorf("the replies of %s: %w; errata records nothing", entry, err)
		}
	}
	return dirs, entries, nil
}

// noLinkOnTheWay refuses dir, an entry's directory below the repository's
// root, when it, its check.NoFile, or a directory above it is a symlink:
// os.Root follows a link that stays inside the repository, so record
// would remove and write where the link leads, and a witness refuses a
// fixture reached through one anyway. A look that fails below a link,
// as one through a link that leads out of the repository does, gives way
// to the link's refusal, which names it.
func noLinkOnTheWay(repo *os.Root, dir string) error {
	var failed error
	for p := dir + check.NoFile; p != "."; p, dir = dir, path.Dir(dir) {
		fi, err := repo.Lstat(p)
		switch {
		case errors.Is(err, fs.ErrNotExist):
		case err != nil:
			failed = err
		case fi.Mode()&fs.ModeSymlink != 0:
			return fmt.Errorf("%s is a symlink, and errata plugin record writes through none, since the fixture would be written where it leads; errata records nothing", p)
		}
	}
	return failed
}

// checkReplyPaths refuses replies when a file of one names a path that
// does not fit below its entry's directory (replyPathFits).
func checkReplyPaths(replies []check.Recorded) error {
	for _, r := range replies {
		for _, f := range r.Files {
			if !replyPathFits(f.Path) {
				return fmt.Errorf("the reply of entry %q names the file %q, which is no path inside the fixture; errata records nothing", r.Entry, f.Path)
			}
		}
	}
	return nil
}

// writeReply writes files, the reply of one entry or of one host of it,
// below dir in repo, or dir's check.NoFile beside it for a reply of none,
// and returns the paths it wrote. writeReplies cleared the entry first.
func writeReply(repo *os.Root, dir string, files []check.Reply) ([]string, error) {
	if len(files) == 0 {
		files = []check.Reply{{Path: path.Base(dir) + check.NoFile}}
		dir = path.Dir(dir)
	}
	var written []string
	for _, f := range files {
		p := path.Join(dir, f.Path)
		if err := repo.MkdirAll(path.Dir(p), 0o755); err != nil {
			return nil, err
		}
		if err := repo.WriteFile(p, f.Data, 0o644); err != nil {
			return nil, err
		}
		written = append(written, p)
	}
	return written, nil
}

// clearReply removes what the fixture recorded for an entry at dir: its
// directory and its check.NoFile.
func clearReply(repo *os.Root, dir string) error {
	if err := repo.RemoveAll(dir); err != nil {
		return err
	}
	if err := repo.Remove(dir + check.NoFile); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

// replyPathFits reports whether p, a reply's path as its provider named
// it, is a clean relative path with slashes that stays inside the
// directory it is written below, and holds no character a terminal would
// act on.
func replyPathFits(p string) bool {
	return p != "" && path.Clean(p) == p && filepath.IsLocal(p) && !strings.Contains(p, `\`) && !check.HoldsControl(p) &&
		!(check.Location{File: p}).OutsideOnWindows()
}

// printRecorded says what errata plugin record wrote, the rule's verdict
// on the live system, which the fixture holds unedited, and what is left
// to do: plant the break, copy the repository's files, commit.
func printRecorded(out io.Writer, c check.Check, name string, v check.Verdict, written []string) error {
	var b strings.Builder
	for _, p := range written {
		fmt.Fprintf(&b, "wrote %s\n", p)
	}
	fmt.Fprintf(&b, "%s is %s on the live system, and these replies are what it read. Plant in them the break %s must report false on, beside them commit the files of the repository it reads, and review them before you commit: a fixture is committed, and a reply holds what the system held.\n", c.ID, v, c.ID)
	if !slices.Contains(c.Witness, name) {
		fmt.Fprintf(&b, "%s names no witness %s yet: add it to the check's witness list.\n", c.ID, name)
	}
	_, err := io.WriteString(out, b.String())
	return err
}
