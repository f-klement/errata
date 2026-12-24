package truenas

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// validatorEnv names the directory that holds the middleware's validators,
// fetched by make truenas-differential. The test skips without it.
const validatorEnv = "ERRATA_TRUENAS_VALIDATOR"

// validatorSums are the SHA-256 of the files the test runs, as tag
// TS-27.0.1 of github.com/truenas/middleware holds them in
// src/middlewared/middlewared/api/base/validators/, and ejson.py as the
// same tag of github.com/truenas/api_client holds it in
// truenas_api_client/. The test refuses any other content, so a tag that
// moves fails it rather than passing on another validator.
var validatorSums = map[string]string{
	"filters.py":    "7e576a6b3c8f7b3e3d6ba5f28c16d79fb4b48d4dd68d3d7cf6fc389f3cb72de2",
	"options.py":    "4d3f76fb78f326c2af554b7103e20dff8073dc410d3e4a0afd90a65c6bbe77c1",
	"filter_ops.py": "8cd984459fba81240de6005a6093a235813c86134ddd9e79f8a4181542c4c2fd",
	"ejson.py":      "a9aef3690d77a4237bbd5c6d6312003aa0ad2e35dbbd83b8872d598d29a28523",
}

// stricter are the load's refusals of what the middleware takes, each a
// deliberate rule (query.go), by the words of its refusal. A refusal of
// something the middleware takes whose words are none of these fails the
// test, and so does a load of something the middleware refuses.
var stricter = []struct{ words, why string }{
	{"names no field", "filter_list reads a field by its name; an empty name or a number names none"},
	{"is no filter but a string", `a string such as "a=b" reads as a comparison only by the accident of its three characters`},
	{"its operand is an object", "an object reads as the list of its keys, each such a string"},
	{"a character past ASCII", "the C fromisoformat reads UTF-8 to its NUL, which Go's JSON decoding of a lone surrogate changes"},
	{`option "extra" is none of`, "extra changes no fact a rule reads"},
	{`option "force_sql_filters" is none of`, "force_sql_filters changes no fact a rule reads"},
	{"names an empty field, which the load does not take", "an empty name selects or orders by nothing"},
	{"names a field that holds U+FFFD", "Go's JSON decoding writes U+FFFD for a lone surrogate, which pydantic refuses, so the load cannot tell a real one from it"},
	{"a tagged object the load does not take", "the load takes the plain forms of each ejson tag (ejson.go), not every form object_hook decodes"},
	{"below 0, which the load does not take", "a negative offset or limit counts nothing"},
	{"above 9007199254740992, which the load does not take", "an offset past 2^53 is not exact in every JSON reader"},
}

// differentialCases is how many draws one run compares.
const differentialCases = 30000

// The load decides as the middleware's own validators at TS-27.0.1 over
// generated filters and options (#398): ejson's decoding of the request,
// validate_filters and validate_options, and the strict types and lengths
// of the QueryOptions model before them, which
// testdata/middleware/harness.py applies as pydantic does. The harness
// runs only under python3 3.13, whose fromisoformat isoformat.go ports. The draws come from queryGen with a seed of the clock's,
// which a failure names; ERRATA_TRUENAS_SEED replays one. The validators
// run only in a pod, through make truenas-differential, never on a TrueNAS
// host. Planted breaks: the C of C~ taken; a timestamp's day left
// unchecked; the bound on a name's characters left out; the bound of
// OR's depth at 4; a tagged object left unchecked; the harness reading
// with json in place of ejson; strict_str taking a lone surrogate; the
// harness run under another python3 than 3.13.
func TestTheMiddlewaresValidatorAgrees(t *testing.T) {
	dir := os.Getenv(validatorEnv)
	if dir == "" {
		t.Skip(validatorEnv + " is not set: run ci/run-suite.sh make truenas-differential")
	}
	for name, want := range validatorSums {
		b, err := os.ReadFile(filepath.Join(dir, name))
		sum := sha256.Sum256(b)
		if err != nil || hex.EncodeToString(sum[:]) != want {
			t.Fatalf("%s in %s is not the validator of TS-27.0.1 (sha256 %x, %v); fetch it again", name, dir, sum, err)
		}
	}
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Fatalf("no python3 to run the middleware's validators: %v", err)
	}
	seed := uint64(time.Now().UnixNano())
	if s := os.Getenv("ERRATA_TRUENAS_SEED"); s != "" {
		if seed, err = strconv.ParseUint(s, 10, 64); err != nil {
			t.Fatal(err)
		}
	}
	t.Logf("seed %d (ERRATA_TRUENAS_SEED replays it)", seed)

	g := newQueryGen(seed)
	type draw struct{ filters, options string }
	draws := make([]draw, differentialCases)
	var in bytes.Buffer
	for i := range draws {
		d := draw{g.filters(), g.options()}
		draws[i] = d
		line := map[string]*string{"filters": nil, "options": nil}
		if d.filters != "" {
			line["filters"] = &d.filters
		}
		if d.options != "" {
			line["options"] = &d.options
		}
		b, err := json.Marshal(line)
		if err != nil {
			t.Fatal(err)
		}
		in.Write(append(b, '\n'))
	}
	verdicts := runHarness(t, python, dir, &in)
	if len(verdicts) != len(draws) {
		t.Fatalf("the harness gave %d verdicts for %d draws", len(verdicts), len(draws))
	}

	var bothTake, bothRefuse, dates, tags, failures int
	byRule := map[string]int{}
	for i, d := range draws {
		more := member("filters", d.filters, member("options", d.options, ""))
		_, err := ParseSpec(json.RawMessage(queryObject("nas1", "tunable.query", pin, more)))
		takes := verdicts[i] == "ok"
		rule := ""
		if err != nil && takes {
			rule = stricterRule(err.Error())
		}
		switch {
		case err == nil && takes:
			bothTake++
			if strings.Contains(d.filters, `.$date"`) {
				dates++
			}
			if strings.Contains(d.filters, `{"$`) {
				tags++
			}
		case err != nil && !takes:
			bothRefuse++
		case rule != "":
			byRule[rule]++
		default:
			failures++
			if failures <= 20 {
				t.Errorf("%s: the middleware says %s, the load %v", more, verdicts[i], err)
			}
		}
	}
	t.Logf("%d draws: both take %d (%d with a .$date, %d with a tagged object), both refuse %d, the load is stricter by rule %v, disagree %d",
		len(draws), bothTake, dates, tags, bothRefuse, byRule, failures)
	if bothTake < len(draws)/10 || bothRefuse < len(draws)/10 || dates < len(draws)/100 || tags < len(draws)/100 {
		t.Errorf("the draws reach too little: both take %d, both refuse %d, with a .$date %d, with a tagged object %d", bothTake, bothRefuse, dates, tags)
	}
}

// member is `"name":value,` before rest, or rest where value is "".
func member(name, value, rest string) string {
	if value == "" {
		return rest
	}
	if rest != "" {
		rest = "," + rest
	}
	return quote(name) + ":" + value + rest
}

// stricterRule is the words of the rule of stricter that refusal names,
// or "".
func stricterRule(refusal string) string {
	for _, s := range stricter {
		if strings.Contains(refusal, s.words) {
			return s.words
		}
	}
	return ""
}

// runHarness runs the harness over in, a draw a line, and returns its
// verdict for each: ok, or no and why.
func runHarness(t *testing.T, python, dir string, in *bytes.Buffer) []string {
	t.Helper()
	harness, err := filepath.Abs(filepath.Join("testdata", "middleware", "harness.py"))
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(t.Context(), python, "-I", harness, dir)
	cmd.Stdin = in
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("the harness failed: %v\n%s", err, stderr.String())
	}
	var verdicts []string
	sc := bufio.NewScanner(bytes.NewReader(out))
	sc.Buffer(make([]byte, 1<<20), 1<<20)
	for sc.Scan() {
		verdicts = append(verdicts, sc.Text())
	}
	return verdicts
}
