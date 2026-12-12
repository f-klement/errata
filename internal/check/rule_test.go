package check

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"
)

type noValues struct{}

func (noValues) Extract(context.Context, string) ([]Value, error) { return nil, nil }
func (noValues) ExtractWith(context.Context, string, map[string][]Value) ([]Value, error) {
	return nil, nil
}

// computing describes c's extractors as ones that can return a not literal
// value, as a shell or CI reader's are.
func computing(c *Check) {
	for i := range c.Rule().Extractors {
		c.Rule().Extractors[i].Description.NotLiteral = true
	}
}

func validRule() Check {
	return Check{
		ID:     "endpoint-agrees",
		Reason: "a reason",
		Scope:  ScopeRepo,
		Kind: &Rule{
			Extractors: []NamedExtractor{{Name: "secret", Extractor: noValues{}}, {Name: "service", Extractor: noValues{}}},
			Agree:      []string{"service", "secret"},
		},
	}
}

// record makes the rule's extractor secret return records of the fields
// name and group.
func record(c *Check) {
	c.Rule().Extractors[0].Description.Shape, c.Rule().Extractors[0].Description.Fields = ShapeRecord, []string{"name", "group"}
}

// live makes the rule's first extractor read the live system through
// kubernetes.
func live(c *Check) {
	c.Rule().Extractors[0].Description.Scope, c.Rule().Extractors[0].Description.Provider = ScopeLive, "kubernetes"
}

// metal makes the rule's second extractor read the live system through
// baremetal.
func metal(c *Check) {
	c.Rule().Extractors[1].Description.Scope, c.Rule().Extractors[1].Description.Provider = ScopeLive, "baremetal"
}

// applied makes the rule's first extractor read what an apply through
// kubernetes would produce.
func applied(c *Check) {
	c.Rule().Extractors[0].Description.Scope, c.Rule().Extractors[0].Description.Provider = ScopeApplied, "kubernetes"
}

// Each case plants one break in an otherwise valid rule and names the refusal
// it must produce.
func TestValidateRule(t *testing.T) {
	cases := []struct {
		name    string
		mutate  func(*Check)
		wantErr string
	}{
		{"valid agree", func(*Check) {}, ""},
		{"valid assert", func(c *Check) { c.Rule().Agree = nil; c.Rule().Assert = "service == secret" }, ""},
		{"valid normalize", func(c *Check) { c.Rule().Normalize = []Normalization{NormalizeLower, NormalizeTrim} }, ""},
		{"valid allow empty", func(c *Check) { c.Rule().AllowEmpty = []string{"secret"} }, ""},
		{"agree names an extractor twice", func(c *Check) { c.Rule().Agree = []string{"service", "secret", "service"} }, `agree names "service" twice`},
		{"allow empty names an extractor twice", func(c *Check) { c.Rule().AllowEmpty = []string{"secret", "secret"} }, `allow_empty names "secret" twice`},
		{"allow empty names an undeclared extractor", func(c *Check) { c.Rule().AllowEmpty = []string{"configmap"} }, `allow_empty names "configmap", which extract does not declare`},
		{"valid skip not literal", func(c *Check) { computing(c); c.Rule().SkipNotLiteral = []string{"service", "secret"} }, ""},
		{"skip not literal names an extractor twice", func(c *Check) { computing(c); c.Rule().SkipNotLiteral = []string{"secret", "service", "secret"} }, `skip_not_literal names "secret" twice`},
		{"skip not literal names an undeclared extractor", func(c *Check) { computing(c); c.Rule().SkipNotLiteral = []string{"configmap"} }, `skip_not_literal names "configmap", which extract does not declare`},
		{"skip not literal names a literal only extractor", func(c *Check) {
			computing(c)
			c.Rule().Extractors[1].Description.NotLiteral = false
			c.Rule().SkipNotLiteral = []string{"service", "secret"}
		}, `skip_not_literal names "service", whose extractor returns only literal values, so it has nothing to leave out`},
		{"skip not literal names the hosts of a live entry", func(c *Check) {
			computing(c)
			c.Rule().Extractors[0].Description.Hosts, c.Rule().Extractors[0].Description.Reads = true, []string{"service"}
			c.Rule().SkipNotLiteral = []string{"service"}
		}, `skip_not_literal names "service", whose values extractor "secret" reads as its hosts; a host left out would not be read`},
		{"valid skip not literal beside a live entry's hosts", func(c *Check) {
			computing(c)
			c.Rule().Extractors[0].Description.Hosts, c.Rule().Extractors[0].Description.Reads = true, []string{"service"}
			c.Rule().SkipNotLiteral = []string{"secret"}
		}, ""},
		{"live rule that reads no live system", func(c *Check) { c.Scope, c.Providers = ScopeLive, []string{"kubernetes"} }, "a live rule reads the live system: give it an extractor that does"},
		{"valid live rule", func(c *Check) { c.Scope, c.Providers = ScopeLive, []string{"kubernetes"}; live(c) }, ""},
		{"live extractor in a repo rule", func(c *Check) { live(c) }, `extractor "secret" reads a live system, so the rule's scope is live, not repo`},
		{"live extractor of another provider", func(c *Check) { c.Scope, c.Providers = ScopeLive, []string{"nomad"}; live(c) },
			`extractor "secret" reads through the provider kubernetes, and the rule names nomad`},
		{"valid live rule of two providers", func(c *Check) {
			c.Scope, c.Providers = ScopeLive, []string{"baremetal", "kubernetes"}
			live(c)
			metal(c)
		}, ""},
		{"live rule of two providers, one read by no entry", func(c *Check) { c.Scope, c.Providers = ScopeLive, []string{"baremetal", "kubernetes"}; live(c) },
			"the rule names the provider baremetal, and no extractor reads through it; give it an entry such as live: with provider: baremetal, or leave baremetal out of provider"},
		{"live rule of two providers, an entry of a third", func(c *Check) { c.Scope, c.Providers = ScopeLive, []string{"nomad", "kubernetes"}; live(c); metal(c) },
			`extractor "service" reads through the provider baremetal, and the rule names nomad, kubernetes; a live rule reads only the systems of the providers it names`},
		{"applied rule that predicts nothing", func(c *Check) { c.Scope, c.Providers = ScopeApplied, []string{"kubernetes"} }, "an applied rule reads what an apply would produce: give it an extractor that does, such as applied:"},
		{"valid applied rule", func(c *Check) { c.Scope, c.Providers = ScopeApplied, []string{"kubernetes"}; applied(c) }, ""},
		{"applied extractor in a repo rule", func(c *Check) { applied(c) }, `extractor "secret" reads what an apply would produce, so the rule's scope is applied, not repo`},
		{"applied extractor in a live rule", func(c *Check) { c.Scope, c.Providers = ScopeLive, []string{"kubernetes"}; applied(c) },
			`extractor "secret" reads what an apply would produce, so the rule's scope is applied, not live`},
		{"applied extractor of another provider", func(c *Check) { c.Scope, c.Providers = ScopeApplied, []string{"nomad"}; applied(c) },
			`extractor "secret" reads through the provider kubernetes, and the rule names nomad; an applied rule`},
		{"timeout on a rule", func(c *Check) { c.Timeout = time.Second }, "timeout applies to a program check and a generated check"},
		{"in_place on a rule", func(c *Check) { c.InPlace = true }, "in_place applies to a program check and a generated check"},
		{"no extractor", func(c *Check) { c.Rule().Extractors = nil; c.Rule().Agree = nil; c.Rule().Assert = "x" }, "extract is required for a rule"},
		{"neither agree nor assert", func(c *Check) { c.Rule().Agree = nil }, "a rule needs agree or assert"},
		{"empty agree", func(c *Check) { c.Rule().Agree = []string{} }, "a rule needs agree or assert"},
		{"blank assert", func(c *Check) { c.Rule().Agree = nil; c.Rule().Assert = " \n" }, "a rule needs agree or assert"},
		{"agree and assert", func(c *Check) { c.Rule().Assert = "true" }, "agree and assert are both set"},
		{"agree names an undeclared extractor", func(c *Check) { c.Rule().Agree = append(c.Rule().Agree, "configmap") }, `agree names "configmap", which extract does not declare`},
		{"agree names a map extractor", func(c *Check) { c.Rule().Extractors[0].Description.Shape = ShapeMap },
			`agree names "secret", whose extractor hands assert each mapping whole (as: map); agree compares flat values, so write an assert, or leave as: map out`},
		{"valid agree over a field of records", func(c *Check) { record(c); c.Rule().Agree = []string{"service", "secret.group"} }, ""},
		{"valid agree over two fields of records", func(c *Check) {
			record(c)
			c.Rule().Extractors = c.Rule().Extractors[:1]
			c.Rule().Agree = []string{"secret.name", "secret.group"}
		}, ""},
		{"agree names a record extractor whole", func(c *Check) { record(c) },
			`agree names "secret", whose extractor returns records (as: record); agree compares flat values, so name one field, such as secret.name, or write an assert`},
		{"agree names a field records lack", func(c *Check) { record(c); c.Rule().Agree = []string{"service", "secret.url"} },
			`agree names "secret.url", but the records of extractor "secret" have no field "url"; their fields are name, group`},
		{"agree names a field of a flat extractor", func(c *Check) { c.Rule().Agree = []string{"service", "secret.group"} },
			`agree names "secret.group", but extractor "secret" returns no record, so it has no field "group"`},
		{"agree names a field twice", func(c *Check) { record(c); c.Rule().Agree = []string{"service", "secret.name", "secret.name"} },
			`agree names "secret.name" twice`},
		// Every name that is no CEL identifier is refused, under agree and
		// assert alike, the empty one among them. No name holds a dot, so
		// x.f always splits at its first dot.
		{"an extractor named the empty string", func(c *Check) {
			record(c)
			c.Rule().Extractors[0].Name = ""
			c.Rule().Agree = []string{"service", ".group"}
		}, `extractor "": a rule refers to an extractor by its name, so the name must be letters, digits and _, must not start with a digit and must not be one of CEL's reserved words`},
		{"an extractor named the empty string under assert", func(c *Check) {
			c.Rule().Extractors[0].Name = ""
			c.Rule().Agree = nil
			c.Rule().Assert = "service.size() > 0"
		}, `extractor "": a rule refers to an extractor by its name`},
		{"an extractor's name with a dot", func(c *Check) {
			c.Rule().Extractors[0].Name = "secret.url"
			c.Rule().Agree = []string{"service", "secret.url"}
		}, `extractor "secret.url": a rule refers to an extractor by its name`},
		{"an extractor's name with a hyphen", func(c *Check) {
			c.Rule().Extractors[0].Name = "s3-endpoint"
			c.Rule().Agree = []string{"service", "s3-endpoint"}
		}, `extractor "s3-endpoint": a rule refers to an extractor by its name`},
		{"an extractor's name with a space", func(c *Check) {
			c.Rule().Extractors[0].Name = "the secret"
			c.Rule().Agree = []string{"service", "the secret"}
		}, `extractor "the secret": a rule refers to an extractor by its name`},
		{"an extractor's name that starts with a digit", func(c *Check) {
			c.Rule().Extractors[0].Name = "3d"
			c.Rule().Agree = []string{"service", "3d"}
		}, `extractor "3d": a rule refers to an extractor by its name`},
		{"an extractor named by a reserved word", func(c *Check) {
			c.Rule().Extractors[0].Name = "in"
			c.Rule().Agree = []string{"service", "in"}
		}, `extractor "in": a rule refers to an extractor by its name`},
		{"valid extractor names of letters, digits and _", func(c *Check) {
			c.Rule().Extractors[0].Name = "_s3_Endpoint9"
			c.Rule().Agree = []string{"service", "_s3_Endpoint9"}
		}, ""},
		{"agree names a field that holds a dot", func(c *Check) { record(c); c.Rule().Agree = []string{"service", "secret.name.group"} },
			`agree names "secret.name.group", but the records of extractor "secret" have no field "name.group"`},
		{"agree names an entry that ends in its dot", func(c *Check) { c.Rule().Agree = []string{"service", "secret."} },
			`agree names "secret.", which ends in a dot and so names no field; write "secret" for the extractor, or secret.<field> for a field of its records`},
		{"agree names a record extractor's entry that ends in its dot", func(c *Check) { record(c); c.Rule().Agree = []string{"service", "secret."} },
			`agree names "secret.", which ends in a dot and so names no field; name one field, such as secret.name`},
		{"agree names a map extractor's entry that ends in its dot", func(c *Check) {
			c.Rule().Extractors[0].Description.Shape = ShapeMap
			c.Rule().Agree = []string{"service", "secret."}
		}, `agree names "secret.", which ends in a dot and so names no field; its extractor hands assert each mapping whole (as: map), so write an assert, or leave as: map out`},
		{"agree names an entry that ends in its dot twice", func(c *Check) { c.Rule().Agree = []string{"service", "secret.", "secret."} },
			`agree names "secret." twice`},
		{"agree names an undeclared entry that ends in its dot", func(c *Check) { c.Rule().Agree = []string{"service", "secret", "nope."} },
			`agree names "nope.", which extract does not declare`},
		{"agree names an entry that starts with a dot", func(c *Check) { record(c); c.Rule().Agree = []string{"service", ".group"} },
			`agree names ".group", which extract does not declare`},
		{"valid assert over a map extractor", func(c *Check) {
			c.Rule().Extractors[0].Description.Shape = ShapeMap
			c.Rule().Agree = nil
			c.Rule().Assert = "x"
		}, ""},
		{"extractor agree leaves out", func(c *Check) { c.Rule().Agree = []string{"service"} }, `extractor "secret" is declared but agree does not name it`},
		{"valid compare semver", func(c *Check) { c.Rule().Compare = CompareSemver }, ""},
		{"valid compare text", func(c *Check) { c.Rule().Compare = CompareText }, ""},
		{"unknown compare", func(c *Check) { c.Rule().Compare = "version" }, `compare "version" must be one of text, semver, image`},
		{"compare on assert", func(c *Check) { c.Rule().Agree = nil; c.Rule().Assert = "x"; c.Rule().Compare = CompareText },
			`compare "text" applies to agree; assert compares in its expression, with semver() and semver_satisfies() for versions and image_ref() for image references`},
		{"unknown normalize", func(c *Check) { c.Rule().Normalize = []Normalization{NormalizeTrim, "upper"} }, `normalize "upper" must be one of trim, lower`},
		{"missing reason", func(c *Check) { c.Reason = "" }, "reason is required"},
		{"bad id", func(c *Check) { c.ID = "Garage" }, "lower-case words"},
		{"unknown scope", func(c *Check) { c.Scope = "cluster" }, `scope "cluster"`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c := validRule()
			tc.mutate(&c)
			err := c.Validate()
			if tc.wantErr == "" {
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("error = %v, want it to contain %q", err, tc.wantErr)
			}
			if !strings.Contains(err.Error(), `check "`+c.ID+`"`) {
				t.Fatalf("error = %v, want it to name the check", err)
			}
		})
	}
}

// A live or applied rule whose one extractor of its scope reads through
// another provider is refused for that alone: it is not also told to give
// itself an extractor of its scope. Planted break: scopeErrors adding the
// no-extractor message beside another error.
func TestValidateRuleRefusesAnotherProvidersExtractorOnce(t *testing.T) {
	for _, scope := range []Scope{ScopeLive, ScopeApplied} {
		c := validRule()
		c.Scope, c.Providers = scope, []string{"nomad"}
		if scope == ScopeLive {
			live(&c)
		} else {
			applied(&c)
		}
		err := c.Validate()
		if err == nil || !strings.Contains(err.Error(), "reads through the provider kubernetes, and the rule names nomad") || strings.Contains(err.Error(), "give it an extractor that does") {
			t.Errorf("%s: error = %v, want the provider refused alone", scope, err)
		}
	}
}

// An agree entry that ends in its dot is refused once, for the dot: its
// extractor counts as named, so it is not also refused as left out, and the
// entry is not refused as one extract does not declare.
func TestValidateRefusesAnEntryEndingInADotOnce(t *testing.T) {
	c := validRule()
	c.Rule().Agree = []string{"service", "secret."}
	err := c.Validate()
	if err == nil || !strings.Contains(err.Error(), `agree names "secret.", which ends in a dot`) {
		t.Fatalf("error = %v, want the entry refused for its dot", err)
	}
	for _, not := range []string{"declared but agree does not name it", "which extract does not declare"} {
		if strings.Contains(err.Error(), not) {
			t.Errorf("error = %v, want it not to contain %q", err, not)
		}
	}
}

// With assert, an extractor that no agree names is not left out: the
// expression refers to it. The unused-extractor refusal is agree's alone.
func TestValidateAssertNeedsNoAgreeCoverage(t *testing.T) {
	c := validRule()
	c.Rule().Agree = nil
	c.Rule().Assert = "service == 'x'"
	if err := c.Validate(); err != nil {
		t.Fatalf("assert rule rejected: %v", err)
	}
}

func TestValidateRuleReportsEveryProblem(t *testing.T) {
	c := validRule()
	c.Timeout = time.Second
	c.Rule().Agree = []string{"configmap"}
	c.Rule().Normalize = []Normalization{"upper"}
	err := c.Validate()
	if err == nil {
		t.Fatal("broken rule validated")
	}
	for _, want := range []string{"timeout applies to a program check and a generated check", `agree names "configmap"`, `extractor "secret" is declared`, `extractor "service" is declared`, `normalize "upper"`} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q does not mention %s", err, want)
		}
	}
}

// A rule with no compare compares as text; one with compare, by it.
func TestComparison(t *testing.T) {
	for _, c := range []struct{ set, want Compare }{{"", CompareText}, {CompareText, CompareText}, {CompareSemver, CompareSemver}} {
		if got := (Rule{Compare: c.set}).Comparison(); got != c.want {
			t.Errorf("Comparison() of compare %q = %q, want %q", c.set, got, c.want)
		}
	}
}

func TestIsRule(t *testing.T) {
	if valid().IsRule() {
		t.Error("program check reported as a rule")
	}
	if !validRule().IsRule() {
		t.Error("rule not reported as a rule")
	}
}

// A scope that is not a scope at all is one mistake, so a rule reports it
// once, not also as a scope other than repo.
func TestValidateRuleReportsABadScopeOnce(t *testing.T) {
	for _, scope := range []Scope{"", "Repo", "cluster"} {
		c := validRule()
		c.Scope = scope
		err := c.Validate()
		if err == nil {
			t.Fatalf("scope %q validated", scope)
		}
		if n := strings.Count(err.Error(), "scope "); n != 1 {
			t.Errorf("scope %q: %d scope errors in %q, want 1", scope, n, err)
		}
		if !strings.Contains(err.Error(), "must be one of repo, live, applied") {
			t.Errorf("scope %q: error %q does not name the scopes", scope, err)
		}
	}
}

// Normalized is the one home of the normalisation: the rule runner groups
// values with it, and a report that groups Extracted must get the same groups.
func TestNormalized(t *testing.T) {
	cases := []struct {
		normalize []Normalization
		in, want  string
	}{
		{nil, " S3.Internal\n", " S3.Internal\n"},
		{[]Normalization{NormalizeTrim}, " S3.Internal\n", "S3.Internal"},
		{[]Normalization{NormalizeLower}, " S3.Internal\n", " s3.internal\n"},
		{[]Normalization{NormalizeTrim, NormalizeLower}, " S3.Internal\n", "s3.internal"},
		{[]Normalization{NormalizeLower, NormalizeTrim}, " S3.Internal\n", "s3.internal"},
		{[]Normalization{NormalizeTrim}, "\u00a0x\t", "x"},
		{[]Normalization{NormalizeLower}, "ÄB", "äb"},
	}
	for _, tc := range cases {
		r := Rule{Normalize: tc.normalize}
		if got := r.Normalized(tc.in); got != tc.want {
			t.Errorf("Normalize %v: Normalized(%q) = %q, want %q", tc.normalize, tc.in, got, tc.want)
		}
	}
}

// An extractor that did not build is reported where it failed, so
// skip_not_literal does not report it a second time, and one whose
// description says it returns literal values only is refused.
func TestValidateSkipNotLiteralKinds(t *testing.T) {
	c := validRule()
	c.Rule().Extractors[0].Extractor = nil
	c.Rule().SkipNotLiteral = []string{"secret"}
	if err := c.Validate(); err != nil {
		t.Fatalf("an extractor that did not build: %v", err)
	}
	c.Rule().Extractors[0].Extractor = noValues{}
	err := c.Validate()
	if want := `skip_not_literal names "secret", whose extractor returns only literal values`; err == nil || !strings.Contains(err.Error(), want) {
		t.Fatalf("error = %v, want it to contain %q", err, want)
	}
	// With its kind, the message names it.
	c.Rule().Extractors[0].Description.Label = "ini, git dialect on .gitconfig"
	err = c.Validate()
	if want := `skip_not_literal names "secret", whose kind of extractor, ini, git dialect on .gitconfig, returns only literal values, so it has nothing to leave out`; err == nil || !strings.Contains(err.Error(), want) {
		t.Fatalf("error = %v, want it to contain %q", err, want)
	}
}

// A live rule with no extractor is refused for that alone, not also for
// reading no live system. Planted break: liveErrors counting a rule with
// no extractor.
func TestALiveRuleWithNoExtractorIsRefusedOnce(t *testing.T) {
	c := validRule()
	c.Scope, c.Providers = ScopeLive, []string{"kubernetes"}
	c.Rule().Extractors, c.Rule().Agree, c.Rule().Assert = nil, nil, "x"
	got := fmt.Sprint(c.Rule().Validate(c))
	if !strings.Contains(got, "extract is required for a rule") || strings.Contains(got, "a live rule reads the live system") {
		t.Errorf("errors %s, want extract required alone", got)
	}
}
