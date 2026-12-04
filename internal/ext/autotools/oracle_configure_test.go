package autotools

import (
	"encoding/json"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// The trace shows a macro's arguments as m4 collected them, before the
// macro reads them again: AC_CONFIG_FILES([hello]) with hello defined
// traces hello, and config.status creates the file the definition names.
// So for each macro whose argument the configure script reads, the oracle
// also runs the configure script, with --no-create so that it writes
// config.status and runs nothing else, and asks the script and
// config.status what they read. config.status --help lists a word as the
// script writes it, and config.status reads the list again through eval
// when it creates the files, where the shell expands ~ and redirects at <
// and >. So for the macros whose words name files config.status creates,
// the oracle runs config.status too and lists the files it created
// (statusAnswer).

// readsTrace are the macros whose argument the configure script does not
// read, with the program that reads it instead.
var readsTrace = map[string]string{
	"AC_PREREQ":            "autoconf checks the version as it runs, and the configure script does not hold it",
	"PKG_PREREQ":           "pkg.m4 checks the version as autoconf runs, and the configure script does not hold it",
	"AC_CONFIG_MACRO_DIR":  "aclocal and autoreconf read the trace, and the configure script does not hold it",
	"AC_CONFIG_MACRO_DIRS": "aclocal and autoreconf read the trace, and the configure script does not hold it",
	"AM_INIT_AUTOMAKE":     "automake reads the trace, and the configure script does not hold the options",
}

// scriptReaders read, from the work directory after the configure script
// ran, what the script or config.status read of each macro's argument, as
// the answer's text: a JSON list of strings, or "none: " and why.
var scriptReaders = map[string]func(t *testing.T, work string) string{
	"AC_CONFIG_FILES":      statusReader("Configuration files:", ""),
	"AC_CONFIG_HEADERS":    statusReader("Configuration headers:", ""),
	"AC_CONFIG_LINKS":      statusReader("Configuration links:", ""),
	"AC_CONFIG_TESTDIR":    statusReader("Configuration commands:", "/atconfig"),
	"AC_CONFIG_SUBDIRS":    subdirs,
	"AC_CONFIG_SRCDIR":     varReader("ac_unique_file"),
	"AC_CONFIG_LIBOBJ_DIR": varReader("ac_config_libobj_dir"),
	"AC_CONFIG_AUX_DIR":    auxDir,
}

// configureAnswer is the configure script's answer for macro's argument in
// work, where autoconf wrote the script and traced the answer trace, or
// "" for a macro whose first answer is the script's already.
func configureAnswer(t *testing.T, work, macro string, trace []string) string {
	t.Helper()
	if why, ok := readsTrace[macro]; ok {
		return "none: " + why
	}
	read, ok := scriptReaders[macro]
	if !ok {
		return ""
	}
	prepare(t, work, macro, trace)
	if out, err := run(t, work, "sh", "./configure", "--no-create", "--no-recursion"); err != nil {
		return "error: " + lastLine(out)
	}
	return read(t, work)
}

// prepare writes the files the configure script looks for before it runs:
// the source file AC_CONFIG_SRCDIR names and the install-sh of the
// directory AC_CONFIG_AUX_DIR names, each as the trace names it, and an
// install-sh at the top, where autoconf 2.69's AC_CONFIG_SUBDIRS looks for
// one when no macro names the directory. The script fails when it reads
// another name.
func prepare(t *testing.T, work, macro string, trace []string) {
	t.Helper()
	paths := []string{"install-sh"}
	for _, name := range trace {
		paths = append(paths, map[string]string{"AC_CONFIG_SRCDIR": name, "AC_CONFIG_AUX_DIR": filepath.Join(name, "install-sh")}[macro])
	}
	for _, path := range paths {
		if path == "" || !filepath.IsLocal(path) {
			continue
		}
		if err := os.MkdirAll(filepath.Join(work, filepath.Dir(path)), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(work, path), nil, 0o755); err != nil {
			t.Fatal(err)
		}
	}
}

// statusReader reads the list config.status --help prints under heading.
func statusReader(heading, suffix string) func(t *testing.T, work string) string {
	return func(t *testing.T, work string) string {
		t.Helper()
		return statusList(t, work, heading, suffix)
	}
}

// statusList is the list config.status --help prints under heading, each
// entry without suffix.
func statusList(t *testing.T, work, heading, suffix string) string {
	t.Helper()
	out, err := run(t, work, "sh", "./config.status", "--help")
	if err != nil {
		return "error: config.status --help: " + lastLine(out)
	}
	_, list, _ := strings.Cut(out, heading+"\n")
	list, _, _ = strings.Cut(list, "\n\n")
	vals := []string{}
	for _, f := range strings.Fields(list) {
		vals = append(vals, strings.TrimSuffix(f, suffix))
	}
	return marshal(vals)
}

// subdirs is the subdirs output variable config.log records.
func subdirs(t *testing.T, work string) string {
	t.Helper()
	log, err := os.ReadFile(filepath.Join(work, "config.log"))
	if err != nil {
		t.Fatal(err)
	}
	m := regexp.MustCompile(`(?m)^subdirs='(.*)'$`).FindSubmatch(log)
	if m == nil {
		return "none: config.log records no subdirs"
	}
	return marshal(strings.Fields(string(m[1])))
}

// varReader reads the value the configure script's last assignment of
// name gives.
func varReader(name string) func(t *testing.T, work string) string {
	return func(t *testing.T, work string) string {
		t.Helper()
		return lastVar(t, work, name)
	}
}

// lastVar is the value the configure script's last assignment of name
// gives, read by sh.
func lastVar(t *testing.T, work, name string) string {
	t.Helper()
	script, err := os.ReadFile(filepath.Join(work, "configure"))
	if err != nil {
		t.Fatal(err)
	}
	lines := submatches(script, `(?m)^(`+name+`=.*)$`)
	if len(lines) == 0 {
		return "none: the configure script does not set " + name
	}
	return marshal([]string{shellVar(t, []byte(lines[len(lines)-1]), name)})
}

// auxDir is the first directory the configure script looks for install-sh
// in, as autoconf 2.69 writes the loop; 2.72 writes the loop only when a
// macro needs the directory's programs.
func auxDir(t *testing.T, work string) string {
	t.Helper()
	script, err := os.ReadFile(filepath.Join(work, "configure"))
	if err != nil {
		t.Fatal(err)
	}
	list := submatches(script, `(?m)^for ac_dir in (.*); do$`)
	for _, l := range list {
		if strings.Contains(l, `"$srcdir"/`) {
			return marshal([]string{shellVar(t, []byte(`ac_dir=$(set -- `+l+`; printf %s "$1")`), "ac_dir")})
		}
	}
	return "none: the configure script does not look for the directory"
}

// createsFiles are the macros whose words name the files config.status
// creates, with where each word names the inputs: after its first :, or
// for a word with none, AC_CONFIG_FILES' and AC_CONFIG_HEADERS' word and
// .in.
var createsFiles = map[string]bool{"AC_CONFIG_FILES": true, "AC_CONFIG_HEADERS": true, "AC_CONFIG_LINKS": true}

// statusAnswer is the files config.status creates in work, after the
// configure script wrote it, from the inputs each word of the trace
// names, or "" for a macro whose words name no file. The files a word of
// the trace names come first, in the trace's order, then any other.
func statusAnswer(t *testing.T, work, macro string, trace []string) string {
	t.Helper()
	if !createsFiles[macro] {
		return ""
	}
	for _, word := range trace {
		writeInputs(t, work, word)
	}
	before := tree(t, work)
	if out, err := run(t, work, "sh", "./config.status"); err != nil {
		return "error: " + lastLine(out)
	}
	after := tree(t, work)
	created := []string{}
	for _, word := range trace {
		if out := output(word); !before[out] && after[out] {
			created = append(created, out)
			before[out] = true
		}
	}
	for _, path := range slices.Sorted(maps.Keys(after)) {
		if !before[path] {
			created = append(created, path)
		}
	}
	return marshal(created)
}

// output is the file config.status creates for a word: the text before
// its first :.
func output(word string) string {
	out, _, _ := strings.Cut(word, ":")
	return out
}

// writeInputs writes the inputs a word names, each empty, where the path
// stays inside work.
func writeInputs(t *testing.T, work, word string) {
	t.Helper()
	out, in, ok := strings.Cut(word, ":")
	inputs := strings.Split(in, ":")
	if !ok {
		inputs = []string{out + ".in"}
	}
	for _, path := range inputs {
		if !filepath.IsLocal(path) {
			continue
		}
		if err := os.MkdirAll(filepath.Join(work, filepath.Dir(path)), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(work, path), nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// tree is the set of paths below work that are not directories, relative
// to it.
func tree(t *testing.T, work string) map[string]bool {
	t.Helper()
	out := map[string]bool{}
	err := filepath.WalkDir(work, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, err := filepath.Rel(work, path)
		out[rel] = true
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func lastLine(out string) string {
	lines := strings.Split(strings.TrimSpace(out), "\n")
	return lines[len(lines)-1]
}

func marshal(vals []string) string {
	out, _ := json.Marshal(vals)
	return string(out)
}
