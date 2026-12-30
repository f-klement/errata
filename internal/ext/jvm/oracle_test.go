package jvm

import (
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/plugin/accepttest"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// The plugin is compared with the tools themselves through corpora of
// generated trees and what each tool made of them: Spring Boot 4.2.1,
// Logback 1.6.10 and Log4j 2.25.3 on Temurin 21, by the oracle in
// testdata/oracle (a Maven project, Oracle.java and one class a tool). No
// JDK is in the CI image, so the corpora are committed. To write them
// again, write the inputs, then run the oracle in a pod with a JDK and
// Maven, never on a session's node:
//
//	ERRATA_JVM_ORACLE_INPUTS=<dir> go test ./internal/ext/jvm -run TestWriteOracleInputs
//	cp -r testdata/oracle <dir>/oracle
//	scripts/run-in-pod.sh --image maven:3.9-eclipse-temurin-21 --memory 2Gi --cpu 2 --copy <dir> -- sh -c \
//	  'cd /work/oracle && mvn -q -B package dependency:copy-dependencies -DoutputDirectory=target/lib &&
//	   mkdir -p /work/empty && cd /work/empty &&
//	   java -Dorg.springframework.boot.logging.LoggingSystem=none -cp "/work/oracle/target/classes:/work/oracle/target/lib/*" oracle.Oracle spring /work/spring.json'
//
// and so for logback and log4j2, each output written to
// testdata/oracle/<tool>-corpus.json. The pod runs in an empty working
// directory, so Spring finds nothing in ./ or ./config/.

// oracleCases is how many trees each corpus holds.
const oracleCases = 400

// oracleInput is one generated tree and what to ask of it, as the oracle
// reads it.
type oracleInput struct {
	Files   map[string]string `json:"files"`
	Args    []string          `json:"args,omitempty"`
	Keys    []string          `json:"keys,omitempty"`
	Loggers []string          `json:"loggers,omitempty"`
}

// springResult is what Spring Boot made of a tree: each key's
// getProperty, or {"error": ...} when it threw, and what the binder bound
// as a list of strings; or the error the application failed to start with.
type springResult struct {
	Input  oracleInput                `json:"input"`
	Error  string                     `json:"error"`
	Active []string                   `json:"active"`
	Props  map[string]json.RawMessage `json:"props"`
	Lists  map[string]json.RawMessage `json:"lists"`
}

// logResult is what Logback or Log4j made of a tree: each named logger's
// own level and its appenders, each appender's file, and the errors the
// tool's status reported.
type logResult struct {
	Input     oracleInput                  `json:"input"`
	Error     string                       `json:"error"`
	Errors    []string                     `json:"errors"`
	Levels    map[string]*string           `json:"levels"`
	Attached  map[string][]string          `json:"attached"`
	Appenders map[string]map[string]string `json:"appenders"`
	Config    string                       `json:"configuration"`
}

// TestWriteOracleInputs writes each corpus's inputs to the directory
// ERRATA_JVM_ORACLE_INPUTS names, for the oracle.
func TestWriteOracleInputs(t *testing.T) {
	dir := os.Getenv("ERRATA_JVM_ORACLE_INPUTS")
	if dir == "" {
		t.Skip("set ERRATA_JVM_ORACLE_INPUTS to write the oracle's inputs")
	}
	for tool, gen := range map[string]func(*rand.Rand) oracleInput{"spring": genSpring, "logback": genLogback, "log4j2": genLog4j2} {
		data, err := json.MarshalIndent(oracleInputs(tool, gen), "", " ")
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, tool+".json"), data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

// oracleInputs are the corpus's inputs, from a generator seeded by the
// tool's name, so a change to a generator shows as a corpus that no longer
// matches.
func oracleInputs(tool string, gen func(*rand.Rand) oracleInput) []oracleInput {
	seed := uint64(len(tool)) * 7919
	r := rand.New(rand.NewPCG(seed, seed))
	out := make([]oracleInput, oracleCases)
	for i := range out {
		out[i] = gen(r)
	}
	return out
}

// readCorpus reads the tool's corpus into results, and fails when its
// inputs are not the generator's.
func readCorpus[R any](t *testing.T, tool string, gen func(*rand.Rand) oracleInput, input func(R) oracleInput) []R {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", "oracle", tool+"-corpus.json"))
	if err != nil {
		t.Fatal(err)
	}
	var out []R
	if err := json.Unmarshal(data, &out); err != nil {
		t.Fatal(err)
	}
	inputs := oracleInputs(tool, gen)
	if len(out) != len(inputs) {
		t.Fatalf("the %s corpus holds %d cases, the generator draws %d; write it again", tool, len(out), len(inputs))
	}
	for i := range out {
		if !reflect.DeepEqual(input(out[i]), normal(inputs[i])) {
			t.Fatalf("the %s corpus's case %d is not the generator's; write it again", tool, i)
		}
	}
	return out
}

// normal is in as JSON decodes it again, with empty lists left out.
func normal(in oracleInput) oracleInput {
	data, _ := json.Marshal(in)
	var out oracleInput
	_ = json.Unmarshal(data, &out)
	return out
}

func filesOf(in oracleInput) []wire.File {
	names := make([]string, 0, len(in.Files))
	for n := range in.Files {
		names = append(names, n)
	}
	slices.Sort(names)
	out := make([]wire.File, len(names))
	for i, n := range names {
		out[i] = accepttest.File(n, in.Files[n])
	}
	return out
}

// tally counts how each case's reads came out, so a test can hold the
// corpus to reaching the plugin's literal reads, not only its refusals.
type tally struct{ literal, notLiteral, none, refused int }

func (c tally) String() string {
	return fmt.Sprintf("%d literal, %d not literal, %d with no value, %d refused", c.literal, c.notLiteral, c.none, c.refused)
}

// verdict is one read of the plugin's against the oracle: "" when they
// agree.
type verdict func(reply wire.ExtractReply) string

// count adds reply to c, and returns what the oracle check says.
func (c *tally) count(reply wire.ExtractReply, check verdict) string {
	switch {
	case reply.Error != nil:
		c.refused++
		return ""
	case reply.NoValue != nil:
		c.none++
	case slices.ContainsFunc(reply.Values, func(v wire.Value) bool { return v.NotLiteral }):
		c.notLiteral++
		return ""
	default:
		c.literal++
	}
	return check(reply)
}

func texts(vs []wire.Value) []string {
	out := make([]string, len(vs))
	for i, v := range vs {
		out[i] = *v.Text
	}
	return out
}

// TestSpringAgreesWithSpringBoot holds the spring tool to Spring Boot over
// the corpus: a literal value is the text getProperty returned, or the
// list the binder bound, and no value is a property Spring has neither
// way; where Spring failed, the plugin refuses or says not literal.
func TestSpringAgreesWithSpringBoot(t *testing.T) {
	cases := readCorpus(t, "spring", genSpring, func(r springResult) oracleInput { return r.Input })
	var c tally
	for i, k := range cases {
		files := filesOf(k.Input)
		for _, key := range k.Input.Keys {
			spec := springSpec(key, k.Input.Args)
			reply := jvmPlugin.Extract(t, spec, files...)
			if msg := c.count(reply, func(reply wire.ExtractReply) string { return springVerdict(k, key, reply) }); msg != "" {
				t.Errorf("case %d, %s: %s\nfiles: %s", i, spec, msg, accepttest.JSON(k.Input.Files))
			}
		}
	}
	t.Log(c)
	if c.literal < 350 || c.none < 100 {
		t.Errorf("the corpus reached %s; the generator should reach at least 350 literal values and 100 with none", c)
	}
}

// springSpec is the entry that reads key under the profiles the oracle's
// arguments name, or under the files' own when they name none.
func springSpec(key string, args []string) string {
	spec := map[string]any{"tool": "spring", "key": key, "dir": "."}
	for _, a := range args {
		if p, ok := strings.CutPrefix(a, "--spring.profiles.active="); ok {
			spec["profiles"] = []string{}
			if p != "" {
				spec["profiles"] = strings.Split(p, ",")
			}
		}
	}
	return accepttest.JSON(spec)
}

func springVerdict(k springResult, key string, reply wire.ExtractReply) string {
	var prop *string
	var list []string
	if k.Error == "" {
		_ = json.Unmarshal(k.Props[key], &prop)
		_ = json.Unmarshal(k.Lists[key], &list)
	}
	switch {
	case k.Error != "":
		return "Spring failed with " + k.Error + ", and the plugin read " + accepttest.JSON(reply)
	case strings.Contains(string(k.Props[key]), `"error"`):
		return "getProperty threw " + string(k.Props[key]) + ", and the plugin read " + accepttest.JSON(reply)
	case reply.NoValue != nil:
		if prop != nil || list != nil {
			return fmt.Sprintf("the plugin found none (%s), and Spring read %s and %s", *reply.NoValue, k.Props[key], k.Lists[key])
		}
		return ""
	case len(reply.Values) == 1 && prop != nil:
		if got := *reply.Values[0].Text; got != *prop {
			return fmt.Sprintf("the plugin read %q, getProperty %q", got, *prop)
		}
		return ""
	}
	if got := texts(reply.Values); !slices.Equal(got, list) {
		return fmt.Sprintf("the plugin read the list %q, the binder %s and getProperty %s", got, k.Lists[key], k.Props[key])
	}
	return ""
}

// TestLogbackAgreesWithLogback and TestLog4j2AgreesWithLog4j hold the
// logging tools to the libraries over their corpora: each logger's own
// level, the appenders attached to it, and each attached appender's file.
func TestLogbackAgreesWithLogback(t *testing.T) { logAgrees(t, "logback", genLogback, "INFO") }

func TestLog4j2AgreesWithLog4j(t *testing.T) { logAgrees(t, "log4j2", genLog4j2, "ERROR") }

func logAgrees(t *testing.T, tool string, gen func(*rand.Rand) oracleInput, rootDefault string) {
	t.Helper()
	cases := readCorpus(t, tool, gen, func(r logResult) oracleInput { return r.Input })
	var c tally
	for i, k := range cases {
		files := filesOf(k.Input)
		check := func(key, sel string, v verdict) {
			spec := logSpec(tool, key, sel)
			failed := failedFor(k, sel, key)
			reply := jvmPlugin.Extract(t, spec, files...)
			if msg := c.count(reply, func(reply wire.ExtractReply) string {
				if !configured(tool, k.Input) {
					// The tool configures itself without a file, which the
					// plugin says and reads nothing of.
					if reply.NoValue == nil {
						return "no configuration file, and the plugin read " + accepttest.JSON(reply)
					}
					return ""
				}
				if failed != "" {
					return fmt.Sprintf("%s failed with %q, and the plugin read %s", tool, failed, accepttest.JSON(reply))
				}
				return v(reply)
			}); msg != "" {
				t.Errorf("case %d, %s: %s\nfiles: %s", i, spec, msg, accepttest.JSON(k.Input.Files))
			}
		}
		for _, logger := range k.Input.Loggers {
			want := k.Levels[logger]
			check(logger, selLevel, func(reply wire.ExtractReply) string {
				return levelVerdict(reply, want, logger == rootName, rootDefault)
			})
			check(logger, selAppenders, func(reply wire.ExtractReply) string {
				return setVerdict(reply, k.Attached[logger])
			})
		}
		for name, a := range k.Appenders {
			if file, ok := a["file"]; ok && attachedAnywhere(k, name) {
				check(name, selFile, func(reply wire.ExtractReply) string {
					if reply.NoValue != nil || *reply.Values[0].Text != file {
						return fmt.Sprintf("the plugin read %s, the file is %q", accepttest.JSON(reply), file)
					}
					return ""
				})
			}
		}
	}
	t.Log(c)
	if c.literal < 300 || c.none < 100 {
		t.Errorf("the corpus reached %s; the generator should reach at least 300 literal values and 100 with none", c)
	}
}

// failedFor is the first error the tool reported that bears on a read of
// sel for the logger or appender key, "" for none. A reference to an
// appender the file does not define is reported and passed over; an
// appender the tool skipped or failed to make bears on the appenders
// alone; a root level Logback ignores bears on that level alone.
func failedFor(k logResult, sel, key string) string {
	if k.Error != "" {
		return k.Error
	}
	for _, e := range k.Errors {
		low := strings.ToLower(e)
		switch {
		case strings.Contains(e, "Unable to locate appender"):
		case strings.Contains(e, "ROOT logger cannot be set"):
			if sel == selLevel && key == rootName {
				return e
			}
		case strings.Contains(low, "appender") && !strings.Contains(e, "multiple root"):
			if sel != selLevel {
				return e
			}
		default:
			return e
		}
	}
	return ""
}

func configured(tool string, in oracleInput) bool {
	names := logbackNames
	if tool == "log4j2" {
		names = log4j2Names
	}
	for _, n := range names {
		if _, ok := in.Files[n]; ok {
			return true
		}
	}
	return false
}

func attachedAnywhere(k logResult, name string) bool {
	for _, names := range k.Attached {
		if slices.Contains(names, name) {
			return true
		}
	}
	return false
}

func logSpec(tool, key, sel string) string {
	return accepttest.JSON(map[string]string{"tool": tool, "key": key, "select": sel, "dir": "."})
}

func levelVerdict(reply wire.ExtractReply, want *string, root bool, rootDefault string) string {
	switch {
	case reply.NoValue != nil && root && want != nil && *want == rootDefault:
		return ""
	case reply.NoValue != nil && want == nil:
		return ""
	case reply.NoValue == nil && want != nil && *reply.Values[0].Text == *want:
		return ""
	}
	return fmt.Sprintf("the plugin read %s, the tool's level is %v", accepttest.JSON(reply), deref(want))
}

func deref(s *string) any {
	if s == nil {
		return nil
	}
	return *s
}

func setVerdict(reply wire.ExtractReply, want []string) string {
	var got []string
	if reply.NoValue == nil {
		got = texts(reply.Values)
	}
	g, w := slices.Compact(slices.Sorted(slices.Values(got))), slices.Compact(slices.Sorted(slices.Values(want)))
	if !slices.Equal(g, w) {
		return fmt.Sprintf("the plugin read the appenders %q, the tool attached %q", got, want)
	}
	return ""
}
