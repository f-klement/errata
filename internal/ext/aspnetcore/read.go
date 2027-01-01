package aspnetcore

import (
	"fmt"
	"path"
	"strconv"
	"strings"

	"github.com/f-klement/errata/internal/extract/core/pathstep"
	"github.com/f-klement/errata/internal/plugin/sent"
	"github.com/f-klement/errata/internal/plugin/serve"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// The names of the entry's file the kind reads.
const (
	appsettingsName = "appsettings.json"
	launchFileName  = "launchSettings.json"
)

// run is the configuration of one start of the application: its settings,
// the environment and the profile it starts in, and why every value is not
// literal, "" when none needs to be.
type run struct {
	config      merged
	environment string
	profile     string
	why         string
}

// read is the values s selects in the request's files, the entry's file
// first.
func (s spec) read(req wire.ExtractRequest) ([]wire.Value, error) {
	if len(req.Files) == 0 {
		return nil, nil
	}
	x, err := sent.Request(req)
	if err != nil {
		return nil, err
	}
	entry := req.Files[0]
	if s.launch != nil {
		return s.readLaunch(entry)
	}
	if path.Base(entry.Path) != appsettingsName {
		return nil, fmt.Errorf("%s: the entry's file is no appsettings.json, which ASP.NET Core reads in the content root; name the content root's appsettings.json, or set launch to read a launchSettings.json", entry.Path)
	}
	r, err := s.build(x, entry, req.MaxBytes)
	if err != nil {
		return nil, err
	}
	if s.connection != nil {
		return r.connection(*s.connection, s.part)
	}
	return r.values(s.selects)
}

// build lays the configuration of the run s describes over the files.
func (s spec) build(x *sent.Files, entry wire.File, maxBytes int64) (run, error) {
	dir := path.Dir(path.Clean(entry.Path))
	r := run{environment: s.environment}
	var vars hostVars
	if s.profile != nil {
		var err error
		if r, vars, err = profileRun(x, dir, *s.profile); err != nil {
			return run{}, err
		}
	}
	budget := maxBytes * keyBytesPerByte
	base, err := readSettings(entry, budget)
	if err != nil {
		return run{}, err
	}
	var env []setting
	if f, ok := x.File(path.Join(dir, envFile(r.environment))); ok {
		if env, err = readSettings(f, budget); err != nil {
			return run{}, err
		}
	}
	r.config = merge(vars.aspnet, vars.dotnet, base, env, vars.all)
	return r, nil
}

// hostVars are a profile's variables as the three layers of environment
// variables read them: those that start with ASPNETCORE_, those that start
// with DOTNET_, and all.
type hostVars struct{ aspnet, dotnet, all []setting }

// hostLayers are the variables dotnet run starts profile p of file with,
// read as the three layers.
func hostLayers(file string, p profile) hostVars {
	ps := p.environment()
	return hostVars{envLayer(file, "ASPNETCORE_", ps), envLayer(file, "DOTNET_", ps), envLayer(file, "", ps)}
}

// profileRun is the run the profile name of the launchSettings.json beside
// the content root dir starts, but for its configuration, with its
// variables.
func profileRun(x *sent.Files, dir, name string) (run, hostVars, error) {
	p, err := profileOf(x, dir, name)
	if err != nil {
		return run{}, hostVars{}, err
	}
	file := path.Join(dir, launchName)
	vars := hostLayers(file, p)
	r := run{profile: p.name}
	if r.environment, err = environmentOf(file, merge(vars.aspnet, vars.dotnet)); err != nil {
		return run{}, hostVars{}, err
	}
	r.why, err = argsWhy(file, p)
	return r, vars, err
}

// profileOf is the profile name of the launchSettings.json beside the
// content root dir, as dotnet run --launch-profile applies it.
func profileOf(x *sent.Files, dir, name string) (profile, error) {
	file := path.Join(dir, launchName)
	f, ok := x.File(file)
	if !ok {
		return profile{}, fmt.Errorf("%s is not in the repository, and profile reads the launch profile there", file)
	}
	ps, err := readProfiles(f)
	if err != nil {
		return profile{}, err
	}
	return choose(file, ps, name)
}

// environmentOf is the environment the host configuration names: the key
// environment of the variables that start with ASPNETCORE_ or DOTNET_,
// Production when none sets it. One errata cannot read for sure is
// refused, since it names the file the run reads.
func environmentOf(file string, host merged) (string, error) {
	e, ok := host.by[fold("environment")]
	switch {
	case !ok:
		return production, nil
	case e.why != "":
		return "", fmt.Errorf("%s:%d: the profile's environment is not one errata can read: %s", file, e.line, e.why)
	case strings.Contains(*e.value, "/"):
		return "", fmt.Errorf("%s:%d: the profile's environment %s holds a /, and errata reads no appsettings file through one", file, e.line, strconv.Quote(*e.value))
	}
	return *e.value, nil
}

// argsWhy is why every value of profile p is not literal: its
// commandLineArgs pass arguments, which the command line's configuration
// reads over every other layer. An argument that may name the environment,
// the content root or the application changes which files the run reads,
// so a profile that may pass one is refused.
func argsWhy(file string, p profile) (string, error) {
	if p.args == nil || strings.TrimSpace(p.args.text) == "" {
		return "", nil
	}
	for _, k := range []string{"ENVIRONMENT", "CONTENTROOT", "APPLICATIONNAME"} {
		if strings.Contains(fold(p.args.text), k) {
			return "", fmt.Errorf("%s:%d: the profile's commandLineArgs may set %s, which decides the files the application reads", file, p.args.line, strings.ToLower(k))
		}
	}
	return "the profile's commandLineArgs pass arguments, which may set any key over the files", nil
}

// readSettings parses and flattens one appsettings file.
func readSettings(f wire.File, budget int64) ([]setting, error) {
	root, err := parseJSON(f.Data)
	if err != nil {
		return nil, fileErr(f.Path, err)
	}
	return flatten(f.Path, root, budget)
}

// condition is what must hold for a value of r to be the one the
// application holds: the run's environment and profile, and that no layer
// errata cannot see sets the key over it.
func (r run) condition() string {
	c := "environment " + r.environment
	if r.environment == "" {
		c = `environment ""`
	}
	if r.profile != "" {
		c = "profile " + r.profile + ", " + c
	}
	if fold(r.environment) == "DEVELOPMENT" {
		return c + ", unless user secrets, the environment or the command line set the key"
	}
	return c + ", unless the environment or the command line sets the key"
}

// value is s as a reply carries it, with key as its key and text as its
// text, and the run's condition after more.
func (r run) value(s setting, key, text, more string) wire.Value {
	cond := r.condition()
	if more != "" {
		cond = more + ", " + cond
	}
	return wire.Value{Text: &text, File: s.file, Line: s.line, Key: &key, NotLiteral: s.why != "" || r.why != "", Condition: &cond}
}

// values are the settings of r that hold a value and that keep takes, by
// their keys.
func (r run) values(keep func(string) bool) ([]wire.Value, error) {
	var out []wire.Value
	for _, s := range r.config.values() {
		if !keep(s.key) {
			continue
		}
		if len(out) == wire.MaxValues {
			return nil, fmt.Errorf("%s:%d: the configuration holds more than %d values, the limit; name a key", s.file, s.line, wire.MaxValues)
		}
		out = append(out, r.value(s, s.key, *s.value, ""))
	}
	return out, nil
}

// selects reports whether s takes the key: one at s's key or path or below
// it, in any case, or any key when s names neither. An index of the path
// takes the key part that writes it in decimal, as an array's item is
// keyed.
func (s spec) selects(key string) bool {
	switch {
	case s.key != nil:
		k, want := fold(key), fold(*s.key)
		return k == want || strings.HasPrefix(k, want+":")
	case s.path != nil:
		parts := strings.Split(key, ":")
		if len(parts) < len(s.path) {
			return false
		}
		for i, st := range s.path {
			if !stepTakes(st, parts[i]) {
				return false
			}
		}
	}
	return true
}

// stepTakes reports whether a step of a path takes a part of a key.
func stepTakes(st pathstep.Step, part string) bool {
	switch st.Kind {
	case pathstep.Name:
		return fold(st.Name) == fold(part)
	case pathstep.Index:
		return part == strconv.Itoa(st.Index)
	case pathstep.All:
	}
	return true
}

// nothing is why s found no value in files, the entry's file first.
func (s spec) nothing(files []wire.File) string {
	// serve.Reply asks only when the request holds files.
	where := "the configuration of " + files[0].Path
	switch {
	case s.launch != nil:
		return "no launch profile of " + serve.FilesText(files) + " sets " + map[string]string{launchURLs: "a URL", launchPorts: "a URL", launchVariables: "an environment variable"}[*s.launch]
	case s.connection != nil && s.part != nil:
		return fmt.Sprintf("the connection string %s of %s holds no part %s", *s.connection, where, *s.part)
	case s.connection != nil:
		return fmt.Sprintf("%s sets no connection string %s with a value; the environment or the command line may set one", where, *s.connection)
	case s.key != nil:
		return fmt.Sprintf("%s sets no key %s with a value; the environment or the command line may set one", where, strconv.Quote(*s.key))
	case s.path != nil:
		return fmt.Sprintf("%s sets no key at %s with a value; the environment or the command line may set one", where, strconv.Quote(*s.pathText))
	}
	return where + " sets no key with a value"
}
