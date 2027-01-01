// Package launchsettings is the launch-settings extractor: the value one
// environment variable has in each launch profile of a .NET project's
// Properties/launchSettings.json, as dotnet run starts the application
// with it, each value naming its profile. It reads the JSON with the
// parser the facade hands it, since no reader imports another, and runs
// no dotnet.
package launchsettings

import (
	"context"
	"errors"
	"fmt"
	"path"
	"strings"

	"github.com/f-klement/errata/internal/check"
	"github.com/f-klement/errata/internal/extract/core"
)

// Spec reads the variable Variable in every launch profile of File, or in
// the profile named Profile alone, in any case, as dotnet run
// --launch-profile finds it.
type Spec struct {
	core.OneFile
	Variable string `json:"variable"`
	Profile  string `json:"profile,omitempty"`
}

// kindKey is the kind's key, which Kind and Build both use. Build names the
// constant rather than Kind.Key because an env reader's Read calls Build,
// and Build reading Kind would make an initialization cycle.
const kindKey = "launch-settings"

// Kind is the launch-settings kind, which a rule writes under the key
// launch-settings. It is an env reader, after compose.
var Kind = core.Kind[Spec]{Key: kindKey, Place: Place, Resolve: Resolve, Describe: Describe,
	Env: &check.EnvChoice{Order: 100, Chooses: chooses}, EnvRead: envRead}

// fileName is the name dotnet run reads a project's launch profiles from,
// in its Properties directory.
const fileName = "launchSettings.json"

// chooses takes a file named launchSettings.json, in any directory.
func chooses(file string) bool { return path.Base(file) == fileName }

// envRead is the env kind's reader of the variable name in file: Build's,
// over every profile.
func envRead(file, name string, maxBytes int64, p core.Parsers) (check.Extractor, error) {
	return Build(Spec{OneFile: core.OneFile{File: file, MaxBytes: maxBytes}, Variable: name}, p)
}

// Place is s with only what decides where it reads: the file cleaned, and
// no max_bytes.
func Place(s Spec) Spec {
	s.OneFile = s.Place()
	return s
}

// Resolve is s with its max_bytes written out, for errata list.
func Resolve(s Spec) Spec {
	s.OneFile = s.Resolved()
	return s
}

// Describe is what the kind's extractor returns: flat values, some not
// literal, since dotnet run expands a %NAME% from its own environment and a
// profile it does not apply sets nothing.
func Describe(Spec) check.Description {
	return check.Description{Label: kindKey, NotLiteral: true}
}

// maxName is the longest variable or profile name that loads, in bytes,
// so each comparison with a name in the file is a constant cost.
const maxName = 1024

// Build checks s and returns its extractor, which reads the file with
// p.JSON.
func Build(s Spec, p core.Parsers) (check.Extractor, error) {
	src, err := s.Check(kindKey)
	if err != nil {
		return nil, err
	}
	switch {
	case s.Variable == "":
		return nil, errors.New("launch-settings: variable is required")
	case len(s.Variable) > maxName || strings.ContainsAny(s.Variable, "=\x00"):
		return nil, fmt.Errorf("launch-settings: variable %s is no name a process environment holds: write up to %d bytes, with no = and no NUL", core.Quote(s.Variable), maxName)
	case len(s.Profile) > maxName:
		return nil, fmt.Errorf("launch-settings: profile %s is %d bytes long, over the limit of %d", core.Quote(s.Profile), len(s.Profile), maxName)
	}
	return extractor{Source: src, variable: s.Variable, profile: s.Profile, json: p.JSON}, nil
}

// extractor is a built launch-settings extractor.
type extractor struct {
	core.Source
	variable, profile string
	json              func([]byte) (*core.Node, error)
}

// ExtractWith is Extract: the extractor reads no other extractor's values.
func (e extractor) ExtractWith(ctx context.Context, root string, _ map[string][]check.Value) ([]check.Value, error) {
	return e.Extract(ctx, root)
}

// Extract reads the file and returns the variable's value in each profile
// that sets it.
func (e extractor) Extract(ctx context.Context, root string) ([]check.Value, error) {
	return core.ExtractOne(ctx, root, e.Source, e)
}

// FromShared is fromData: a launch settings file has its own bounds, and
// spends none of a set's budget.
func (e extractor) FromShared(data []byte, _ *core.Spent) ([]check.Value, error) {
	return e.fromData(data)
}
