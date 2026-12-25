package terraform

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/rogpeppe/go-internal/txtar"

	"github.com/f-klement/errata/internal/plugin/wire"
)

// testdata/generated.txtar holds root modules a seeded generator composed
// from each seed of generatedSeeds: a variable v declared in a .tf or
// .tf.json file, with or without a default and a type, overridden in an
// override file or replaced by a .tofu file of the same name, set in
// terraform.tfvars, terraform.tfvars.json, auto files whose names sort
// across case and suffix, a hidden auto file, and var files, some of them
// missing, some that do not parse, some that set v to what Terraform
// cannot read without variables and functions. A hidden .tf file declares
// v a second time, which Terraform passes over.
//
// Each case has what terraform console and tofu console made of
// jsonencode(var.v) in its directory, with its var files as -var-file
// arguments, and no verdict: TestGenerated asks the kind for each tool
// and holds every literal value it gives to what that tool printed. A
// literal that is not what the tool made of v is a wrong value, and none
// may be. The answers come from a pod, never from the machine running the
// tests; to write them again:
//
//	ERRATA_TF_CORPUS=<dir> go test ./internal/ext/terraform -run TestRegenerateCorpus
//
// writes the corpus without answers and each case as a directory under
// <dir>, with its -var-file arguments in a file ARGS; then each tool's
// image runs, in each case's directory,
//
//	echo 'jsonencode(var.v)' | <tool> console $(cat ARGS)
//
// and writes one line for each case, "<case> <tool> <status> <base64 of
// the output>", which
//
//	ERRATA_TF_ANSWERS=<file> go test ./internal/ext/terraform -run TestRecordAnswers
//
// writes into the corpus.

const (
	generatedPath  = "testdata/generated.txtar"
	generatedCases = 80 // for each seed
)

// generatedSeeds are the seeds of the corpus.
var generatedSeeds = []uint64{313, 1729, 4099, 6113, 8191}

// nativeValues are the expressions a native file writes for v.
var nativeValues = []string{
	`"a"`, `"eu-west-1"`, `1.50`, `1e3`, `-1`, `5`, `true`, `null`, `"${"x"}"`, `"a${1}"`, `upper("a")`,
	`var.w`, `["a"]`, `{k = 1}`, "<<EOT\nhi\nEOT", `"0x10"`, `"true"`, `"1.0"`, `"é"`, `"é"`, `"%{if true}x%{endif}"`,
	`"$${x}"`, `0.1`, `"07"`,
}

// jsonValues are the values a JSON file writes for v.
var jsonValues = []string{
	`"a"`, `"eu-west-1"`, `1.50`, `1e3`, `-1`, `true`, `null`, `"${\"x\"}"`, `"${upper(\"a\")}"`, `["a"]`,
	`{"k": 1}`, `"true"`, `"1.0"`, `"$${x}"`, `"%{if true}x%{endif}"`, `0.1`,
}

// types are the type constraints v may declare, "" for none.
var types = []string{"", "", "string", "number", "bool", "any", "list(string)"}

// layerNames are the tfvars files Terraform loads on its own that a case
// may hold.
var layerNames = []string{"terraform.tfvars", "terraform.tfvars.json", "a.auto.tfvars", "B.auto.tfvars.json", "c.auto.tfvars", "a.auto.tfvars.json", ".h.auto.tfvars"}

// varFileNames are the var files a case may name.
var varFileNames = []string{"envs/prod.tfvars", "extra.tfvars.json", "terraform.tfvars"}

// genCase is one generated case: its files in order and its var files.
type genCase struct {
	name     string
	paths    []string
	data     map[string]string
	varFiles []string
}

// add writes data to path in c.
func (c *genCase) add(path, data string) {
	if _, ok := c.data[path]; !ok {
		c.paths = append(c.paths, path)
	}
	c.data[path] = data
}

// pick is one of xs.
func pick[T any](r *rand.Rand, xs []T) T { return xs[r.IntN(len(xs))] }

// chance is true p times in 100.
func chance(r *rand.Rand, p int) bool { return r.IntN(100) < p }

// generate is the cases of seed.
func generate(seed uint64) []genCase {
	r := rand.New(rand.NewPCG(seed, seed^0x9e3779b97f4a7c15))
	var out []genCase
	for i := range generatedCases {
		c := genCase{name: fmt.Sprintf("s%d-g%03d", seed, i), data: map[string]string{}}
		main := pick(r, []string{"main.tf", "main.tf", "main.tf.json"})
		declare(r, &c, main)
		if chance(r, 20) {
			declare(r, &c, tofuName(main))
		}
		if chance(r, 20) {
			name := pick(r, []string{"override.tf", "x_override.tf", "override.tf.json"})
			c.add(name, variableBlock(r, strings.HasSuffix(name, ".json"), false))
		}
		if chance(r, 10) {
			c.add(".hidden.tf", "variable \"v\" {\n  default = \"hidden\"\n}\n")
		}
		for _, n := range layerNames {
			if chance(r, 30) {
				c.add(n, layer(r, strings.HasSuffix(n, ".json")))
			}
		}
		for _, n := range varFileNames {
			if chance(r, 25) {
				c.varFiles = append(c.varFiles, n)
				if chance(r, 90) {
					c.add(n, layer(r, strings.HasSuffix(n, ".json")))
				}
			}
		}
		r.Shuffle(len(c.varFiles), func(i, j int) { c.varFiles[i], c.varFiles[j] = c.varFiles[j], c.varFiles[i] })
		out = append(out, c)
	}
	return out
}

// declare adds the file name, declaring w and v, to c: JSON when name
// ends in .json.
func declare(r *rand.Rand, c *genCase, name string) {
	if strings.HasSuffix(name, ".json") {
		c.add(name, "{\"variable\": {\"w\": {\"default\": \"w0\"},\n  \"v\": "+variableBody(r, true, true)+"}}\n")
		return
	}
	c.add(name, "variable \"w\" {\n  default = \"w0\"\n}\n"+variableBlock(r, false, true))
}

// tofuName is the .tofu name of a .tf or .tf.json name.
func tofuName(name string) string {
	if b, ok := strings.CutSuffix(name, ".tf.json"); ok {
		return b + ".tofu.json"
	}
	return strings.TrimSuffix(name, ".tf") + ".tofu"
}

// variableBlock is a variable block of v in a native file, or its JSON
// object in a JSON one, with a default and a type when the draw says so.
func variableBlock(r *rand.Rand, asJSON, mayType bool) string {
	if asJSON {
		return "{\"variable\": {\"v\": " + variableBody(r, true, mayType) + "}}\n"
	}
	return "variable \"v\" {\n" + variableBody(r, false, mayType) + "}\n"
}

// variableBody is the arguments of v's block, or its JSON object.
func variableBody(r *rand.Rand, asJSON, mayType bool) string {
	var parts []string
	if t := pick(r, types); mayType && t != "" {
		if asJSON {
			parts = append(parts, `"type": "`+t+`"`)
		} else {
			parts = append(parts, "  type = "+t+"\n")
		}
	}
	if chance(r, 80) {
		if asJSON {
			parts = append(parts, `"default": `+pick(r, jsonValues))
		} else {
			parts = append(parts, "  default = "+pick(r, nativeValues)+"\n")
		}
	}
	if asJSON {
		return "{" + strings.Join(parts, ", ") + "}"
	}
	return strings.Join(parts, "")
}

// layer is a tfvars file: one that sets v, w alone, or an undeclared u,
// and now and then one that does not parse.
func layer(r *rand.Rand, asJSON bool) string {
	name := pick(r, []string{"v", "v", "v", "w", "u"})
	switch {
	case chance(r, 5):
		return "v = \n"
	case asJSON:
		return "{\n  \"" + name + "\": " + pick(r, jsonValues) + "\n}\n"
	}
	return "# set\n" + name + " = " + pick(r, nativeValues) + "\n"
}

// The corpus's tools, as the answers name them, and the tool field each
// stands for.
var oracleTools = map[string]string{"terraform": toolTerraform, "tofu": toolOpenTofu}

// corpusCase is a case read back from the corpus.
type corpusCase struct {
	name     string
	files    []wire.File
	varFiles []string
	answers  map[string]answer // by tool
}

// answer is what a tool made of a case: its exit status and its output.
type answer struct {
	status int
	output string
}

// readCorpus reads the cases of the corpus at path, in order.
func readCorpus(t *testing.T, path string) (*txtar.Archive, []corpusCase) {
	t.Helper()
	a, err := txtar.ParseFile(path)
	if err != nil {
		t.Fatal(err)
	}
	byName := map[string]*corpusCase{}
	var order []string
	for _, f := range a.Files {
		name, rest, _ := strings.Cut(f.Name, "/")
		c, ok := byName[name]
		if !ok {
			c = &corpusCase{name: name, answers: map[string]answer{}}
			byName[name] = c
			order = append(order, name)
		}
		switch rest {
		case "ARGS":
			c.varFiles = strings.Fields(string(f.Data))
		case "ANSWERS":
			c.answers = parseAnswers(t, string(f.Data))
		default:
			c.files = append(c.files, wire.File{Path: rest, Data: f.Data})
		}
	}
	out := make([]corpusCase, len(order))
	for i, n := range order {
		out[i] = *byName[n]
	}
	return a, out
}

// parseAnswers reads a case's ANSWERS: "<tool> <status> <output, quoted>"
// on each line.
func parseAnswers(t *testing.T, data string) map[string]answer {
	t.Helper()
	out := map[string]answer{}
	for line := range strings.Lines(data) {
		tool, rest, _ := strings.Cut(strings.TrimSuffix(line, "\n"), " ")
		status, quoted, _ := strings.Cut(rest, " ")
		n, err := strconv.Atoi(status)
		if err != nil {
			t.Fatalf("answer %q: %v", line, err)
		}
		text, err := strconv.Unquote(quoted)
		if err != nil {
			t.Fatalf("answer %q: %v", line, err)
		}
		out[tool] = answer{n, text}
	}
	return out
}

// TestRegenerateCorpus writes the corpus without answers, and each case
// as a directory under ERRATA_TF_CORPUS for the tools to answer (see the
// top of this file). It skips without it, as in CI.
func TestRegenerateCorpus(t *testing.T) {
	dir := os.Getenv("ERRATA_TF_CORPUS")
	if dir == "" {
		t.Skip("ERRATA_TF_CORPUS names no directory")
	}
	a := &txtar.Archive{Comment: []byte("Generated by generate() in generated_test.go from its seeds, with what terraform console\nand tofu console made of jsonencode(var.v) in each case; TestRecordAnswers writes ANSWERS.\n")}
	for _, seed := range generatedSeeds {
		for _, c := range generate(seed) {
			for _, p := range c.paths {
				a.Files = append(a.Files, txtar.File{Name: c.name + "/" + p, Data: []byte(c.data[p])})
				write(t, filepath.Join(dir, c.name, filepath.FromSlash(p)), c.data[p])
			}
			args := strings.Join(c.varFiles, " ")
			a.Files = append(a.Files, txtar.File{Name: c.name + "/ARGS", Data: []byte(args + "\n")})
			var flags []string
			for _, f := range c.varFiles {
				flags = append(flags, "-var-file="+f)
			}
			write(t, filepath.Join(dir, c.name, "ARGS"), strings.Join(flags, " ")+"\n")
		}
	}
	if err := os.WriteFile(generatedPath, txtar.Format(a), 0o644); err != nil {
		t.Fatal(err)
	}
}

// write writes data to path, making its directory.
func write(t *testing.T, path, data string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(data), 0o644); err != nil {
		t.Fatal(err)
	}
}

// TestRecordAnswers writes each case's ANSWERS from the lines of the file
// ERRATA_TF_ANSWERS names (see the top of this file). It skips without
// it, as in CI.
func TestRecordAnswers(t *testing.T) {
	path := os.Getenv("ERRATA_TF_ANSWERS")
	if path == "" {
		t.Skip("ERRATA_TF_ANSWERS names no file")
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	byCase := map[string][]string{}
	for line := range strings.Lines(string(raw)) {
		f := strings.Fields(line)
		if len(f) < 3 {
			continue
		}
		out := ""
		if len(f) == 4 {
			b, err := base64.StdEncoding.DecodeString(f[3])
			if err != nil {
				t.Fatalf("%q: %v", line, err)
			}
			out = strings.TrimSpace(string(b))
		}
		byCase[f[0]] = append(byCase[f[0]], f[1]+" "+f[2]+" "+strconv.Quote(out))
	}
	a, err := txtar.ParseFile(generatedPath)
	if err != nil {
		t.Fatal(err)
	}
	var files []txtar.File
	last := ""
	flush := func() {
		if last != "" {
			slices.Sort(byCase[last])
			files = append(files, txtar.File{Name: last + "/ANSWERS", Data: []byte(strings.Join(byCase[last], "\n") + "\n")})
		}
	}
	for _, f := range a.Files {
		name, rest, _ := strings.Cut(f.Name, "/")
		if rest == "ANSWERS" {
			continue
		}
		if name != last {
			flush()
			last = name
		}
		files = append(files, f)
	}
	flush()
	a.Files = files
	if err := os.WriteFile(generatedPath, txtar.Format(a), 0o644); err != nil {
		t.Fatal(err)
	}
}

// consoleValue is the value a tool printed for jsonencode(var.v): the
// JSON text inside the string console prints, read as JSON. console
// quotes the string with JSON's escapes and leaves a ${ as it is, so it
// is read as a JSON string, never as an HCL template. The first line that is
// one is the value: OpenTofu may say after it that it releases the state
// lock.
func consoleValue(out string) (any, bool) {
	var s string
	for line := range strings.Lines(out) {
		if json.Unmarshal([]byte(line), &s) == nil {
			break
		}
	}
	if s == "" {
		return nil, false
	}
	var got any
	d := json.NewDecoder(strings.NewReader(s))
	d.UseNumber()
	if err := d.Decode(&got); err != nil {
		return nil, false
	}
	return got, true
}

// TestGenerated asks the kind for v in each case of the corpus, for each
// tool, and holds every literal value to what the tool printed: the
// string it printed, or the number or bool as JSON writes it. A literal
// where the tool refused the module, printed null, or printed a list or
// an object, is wrong. It counts the cases each way and logs them.
func TestGenerated(t *testing.T) {
	_, cases := readCorpus(t, generatedPath)
	counts := map[string]int{}
	for _, c := range cases {
		for tool, field := range oracleTools {
			ans, ok := c.answers[tool]
			if !ok {
				t.Fatalf("%s: no answer of %s; regenerate the corpus", c.name, tool)
			}
			m := map[string]any{"dir": ".", "variable": "v", "tool": field}
			if len(c.varFiles) > 0 {
				m["var_files"] = c.varFiles
			}
			spec, _ := json.Marshal(m)
			reply := ext.Extract(t, string(spec), c.files...)
			verdict := judge(t, c, tool, ans, reply)
			counts[verdict]++
			if testing.Verbose() && verdict == "unknown where the tool read a value" {
				t.Logf("%s, %s: %s, where the tool printed %q", c.name, tool, strings.Join(shown(reply), " "), ans.output)
			}
		}
	}
	t.Logf("%d cases, two tools: %v", len(cases), counts)
	if counts["literal agrees"] < len(cases)/2 {
		t.Errorf("only %d literal values agree with the tools, of %d asked: %v", counts["literal agrees"], 2*len(cases), counts)
	}
}

// judge fails t when reply gives a literal that is not what the tool
// printed, and names what reply was beside the tool's answer.
func judge(t *testing.T, c corpusCase, tool string, ans answer, reply wire.ExtractReply) string {
	t.Helper()
	literal := reply.Error == nil && reply.NoValue == nil && len(reply.Values) == 1 && !reply.Values[0].NotLiteral
	if !literal {
		if ans.status == 0 {
			return "unknown where the tool read a value"
		}
		return "unknown where the tool refused"
	}
	got := *reply.Values[0].Text
	want, ok := consoleValue(ans.output)
	if ans.status != 0 || !ok {
		t.Errorf("%s, %s: literal %q, but the tool printed %q (status %d)\n%s", c.name, tool, got, ans.output, ans.status, caseText(c))
		return "wrong"
	}
	var w string
	switch x := want.(type) {
	case string:
		w = x
	case json.Number:
		w = x.String()
	case bool:
		w = strconv.FormatBool(x)
	default:
		t.Errorf("%s, %s: literal %q, but the tool printed %q\n%s", c.name, tool, got, ans.output, caseText(c))
		return "wrong"
	}
	if got != w {
		t.Errorf("%s, %s: literal %q, but the tool printed %q\n%s", c.name, tool, got, w, caseText(c))
		return "wrong"
	}
	return "literal agrees"
}

// caseText is c's files, for a message.
func caseText(c corpusCase) string {
	var b strings.Builder
	for _, f := range c.files {
		b.WriteString("-- " + f.Path + " --\n" + string(f.Data))
	}
	return b.String() + "var files: " + strings.Join(c.varFiles, " ")
}
