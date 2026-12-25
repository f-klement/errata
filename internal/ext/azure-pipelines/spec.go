package azurepipelines

import (
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"github.com/f-klement/errata/internal/plugin/wire"
)

// rawSpec is a spec as a request carries it. A member left out is nil.
type rawSpec struct {
	Stage      *string  `json:"stage,omitempty"`
	Job        *string  `json:"job,omitempty"`
	Step       *string  `json:"step,omitempty"`
	Variable   *string  `json:"variable,omitempty"`
	Key        *string  `json:"key,omitempty"`
	Container  *string  `json:"container,omitempty"`
	Repository *string  `json:"repository,omitempty"`
	Templates  []string `json:"templates,omitempty"`
}

// spec is one entry of the kind: what it selects and what it reads there,
// and the templates errata sends with the pipeline.
type spec struct {
	raw rawSpec
	key []step
}

// maxTemplates is the most entries templates may hold: each is a path
// errata checks when the config loads, and its searches name at most
// wire.MaxCandidates paths together.
const maxTemplates = 64

// templateBytes are the bytes an entry of templates may not hold: ? [ ]
// are glob syntax a search's pattern does not read, and { } , are the
// bytes errata refuses in a root it searches.
const templateBytes = "?[]{},"

// variableName matches a variable's name as Azure Pipelines lets a
// pipeline set one: letters, digits, . and _ ("Variable naming
// restrictions" in Azure's Define variables page).
var variableName = regexp.MustCompile(`^[A-Za-z0-9._]+$`)

// parseSpec reads a spec as a build or an extract request carries it, and
// refuses one errata should not have sent or that does not say one thing
// to read. wire's strict decode refuses a member the kind does not
// declare, one in another case, and one written twice.
func parseSpec(raw json.RawMessage) (spec, error) {
	var r rawSpec
	if err := wire.DecodeSpec(raw, &r); err != nil {
		return spec{}, err
	}
	if err := checkNames(r); err != nil {
		return spec{}, err
	}
	if err := checkTemplates(r.Templates); err != nil {
		return spec{}, err
	}
	if err := checkSelectors(r); err != nil {
		return spec{}, err
	}
	s := spec{raw: r}
	if r.Key == nil {
		return s, nil
	}
	var err error
	s.key, err = parsePath(*r.Key)
	return s, err
}

// checkNames refuses a name that is empty or holds a control character,
// and a variable's name Azure Pipelines does not let a pipeline set.
func checkNames(r rawSpec) error {
	for _, f := range []struct {
		field string
		v     *string
	}{{"stage", r.Stage}, {"job", r.Job}, {"step", r.Step}, {"variable", r.Variable}, {"container", r.Container}, {"repository", r.Repository}} {
		switch {
		case f.v == nil:
		case *f.v == "":
			return fmt.Errorf(`%s is ""; name one`, f.field)
		case strings.IndexFunc(*f.v, unicode.IsControl) >= 0:
			return fmt.Errorf("%s %s holds a control character", f.field, q(*f.v))
		}
	}
	if r.Variable != nil && !variableName.MatchString(*r.Variable) {
		return fmt.Errorf("variable %s holds a character other than a letter, a digit, . and _, which a pipeline's variable cannot", q(*r.Variable))
	}
	return nil
}

// checkSelectors refuses selectors that do not go together: a resource
// is read by its alias and a key alone, a step and a stage belong to a
// job, and an entry reads a variable or a key, one of them.
func checkSelectors(r rawSpec) error {
	if err := checkResource(r); err != nil {
		return err
	}
	if r.Stage != nil && r.Job == nil {
		return errors.New("stage takes job: name the job of the stage to read")
	}
	return checkRead(r)
}

// checkRead refuses an entry that reads both a variable and a key, or
// neither, and a variable of a step.
func checkRead(r rawSpec) error {
	switch {
	case r.Variable != nil && r.Key != nil:
		return errors.New("variable and key are both set; an entry reads a variable or a key")
	case r.Variable != nil && r.Step != nil:
		return errors.New("variable reads the value a job's variables give it, and takes no step; read a step's env with key, such as env.NODE_VERSION")
	case r.Variable == nil && r.Key == nil:
		return errors.New("variable or key is required: a variable the job sees, such as NODE_VERSION, or a key, such as pool.vmImage or inputs.versionSpec")
	}
	return nil
}

// checkResource refuses a resource with anything but key, and both
// kinds of resource.
func checkResource(r rawSpec) error {
	switch {
	case r.Container != nil && r.Repository != nil:
		return errors.New("container and repository are both set; an entry reads one resource")
	case (r.Container != nil || r.Repository != nil) && (r.Stage != nil || r.Job != nil || r.Step != nil || r.Variable != nil):
		return errors.New("container and repository read a resource by its alias with key, and take no stage, job, step or variable")
	}
	return nil
}

// checkTemplates refuses templates that errata cannot search as written:
// more than maxTemplates entries, an entry twice, or one that is not a
// path from the top of the repository with a * in its last name alone.
func checkTemplates(templates []string) error {
	if len(templates) > maxTemplates {
		return fmt.Errorf("templates names %d files, more than %d", len(templates), maxTemplates)
	}
	for i, e := range templates {
		if err := templatePath(e); err != nil {
			return fmt.Errorf("templates: %s %w; write a path from the top of the repository, such as ci/steps.yml, with a * in its last name alone, such as ci/*.yml", q(e), err)
		}
		if slices.Contains(templates[:i], e) {
			return fmt.Errorf("templates names %s twice", q(e))
		}
	}
	return nil
}

// templatePath refuses e, an entry of templates, when it is not names
// joined by / inside the repository (wire.CheckPath), holds one of
// templateBytes, or holds a * before its last name.
func templatePath(e string) error {
	if err := wire.CheckPath(e); err != nil {
		return errors.New("is not names joined by / inside the repository, with no name empty, . or .. alone")
	}
	dir, _ := path.Split(e)
	switch {
	case strings.ContainsAny(e, templateBytes):
		return fmt.Errorf("holds %s, which errata does not take in a path it searches for", q(string(e[strings.IndexAny(e, templateBytes)])))
	case strings.Contains(dir, "*"):
		return errors.New("holds a * before its last name")
	}
	return nil
}

// written is the spec as a build reply carries it: its key written one
// way, so two entries that read one place are one place.
func (s spec) written() json.RawMessage {
	r := s.raw
	if s.key != nil {
		k := pathText(s.key)
		r.Key = &k
	}
	out, _ := json.Marshal(r) //nolint:errchkjson // strings alone always marshal
	return out
}

// searches are the searches of s's entry: the files templates names, from
// the top of the repository, an entry without a * by its name and one with
// a * as a pattern of its last name, so errata sends each one that exists
// and the plugin can tell a template that is not there from one the entry
// left out.
func (s spec) searches() []wire.Search {
	if len(s.raw.Templates) == 0 {
		return nil
	}
	top := "."
	search := wire.Search{Dir: &top, Names: []string{}}
	for _, e := range s.raw.Templates {
		if strings.Contains(e, "*") {
			search.Patterns = append(search.Patterns, e)
		} else {
			search.Names = append(search.Names, e)
		}
	}
	return []wire.Search{search}
}

// listed reports whether templates names the file f: an entry is f, or
// matches it with its * standing for any run of bytes but /.
func (s spec) listed(f string) bool {
	for _, e := range s.raw.Templates {
		if ok, _ := path.Match(e, f); ok {
			return true
		}
	}
	return false
}

// what is what s reads, as a message names it.
func (s spec) what() string {
	r := s.raw
	var parts []string
	for _, f := range []struct {
		field string
		v     *string
	}{{"container", r.Container}, {"repository", r.Repository}, {"stage", r.Stage}, {"job", r.Job}, {"step", r.Step}, {"variable", r.Variable}} {
		if f.v != nil {
			parts = append(parts, f.field+" "+q(*f.v))
		}
	}
	if s.key != nil {
		parts = append(parts, "key "+pathText(s.key))
	}
	return strings.Join(parts, ", ")
}

// q is s in double quotes, as a message names a name.
func q(s string) string { return strconv.Quote(s) }
