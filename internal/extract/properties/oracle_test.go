package properties

import (
	"math/rand/v2"
	"os"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/f-klement/errata/internal/extract/core"
	"github.com/f-klement/errata/internal/extract/extracttest"
)

// The properties reader is compared with java.util.Properties.load through a
// corpus of generated files and what Java made of each
// (extracttest.OracleCase). Java is not in the CI image, so the corpus is
// committed, and TestRegenerateOracleCorpora writes it again where it is
// installed:
//
//	ERRATA_JAVA=/path/to/jdk/bin/java go test ./internal/extract/properties -run TestRegenerateOracleCorpora
//
// The corpus of this commit came from Temurin 21.0.12.1.
const javaCorpus = "testdata/oracle/properties-java.json"

// TestRegenerateOracleCorpora writes the corpus again from ERRATA_JAVA.
func TestRegenerateOracleCorpora(t *testing.T) {
	java := os.Getenv("ERRATA_JAVA")
	if java == "" {
		t.Skip("set ERRATA_JAVA to write the oracle corpus again")
	}
	extracttest.WriteCorpus(t, javaCorpus, propertiesInputs(), java, "testdata/oracle/PropertiesOracle.java")
}

// propertiesPieces are what generated .properties files are made of: every
// separator, white space, line break, comment character and escape, and the
// escapes Java refuses.
var propertiesPieces = []string{
	"a", "B", "k.x", "=", ":", " ", "\t", "\f", "\\", "\\\\", "\\\n", "\\\r\n", "\\\r", "\n", "\n", "\r\n", "\r",
	"#", "!", "\\u0041", "\\u00e9", "\\uD83D\\uDE00", "\\uD83D", "\\uDE00", "\\u12", "é", "\\t", "\\n",
	"\\z", "\\ ", "\\=", "\\:", "\\#", " \\\n   ", "\n  # c\n", "\n! c\n",
	// White space and line breaks Java does not take, and bytes that are not
	// UTF-8, which the oracle read as U+FFFD and encoding: utf-8 refuses.
	"\v", "\u0085", "\u2028", "\xff", "\xe2\x82", "\xed\xa0\x80", "\xf0\x9f\x98",
}

func propertiesInputs() []string {
	return extracttest.GenerateCorpus(41, func(r *rand.Rand) string {
		var b strings.Builder
		for range r.IntN(30) {
			b.WriteString(propertiesPieces[r.IntN(len(propertiesPieces))])
		}
		return b.String()
	})
}

// The properties reader, with encoding: utf-8, reads every file of the corpus
// that is UTF-8 as Properties.load read it: the same keys and values in
// order, and a refusal where Java threw. The oracle read through a UTF-8
// Reader that puts U+FFFD for a byte that is not UTF-8, and
// PropertyResourceBundle's decoder reads the same file alike, since both
// are Java's UTF-8 decoder until it meets such a byte; utf-8 refuses every
// other file of the corpus. A file whose entries hold a surrogate escape
// that no escape pairs is refused, and read the same up to it
// (agreesUpToALoneSurrogate).
func TestPropertiesAgreesWithJava(t *testing.T) {
	var valid []extracttest.OracleCase
	lone := 0
	for _, c := range extracttest.ReadCorpus(t, javaCorpus, propertiesInputs()) {
		if utf8.Valid(c.File()) && c.Refused == "" && slices.ContainsFunc(c.Entries, holdsLoneSurrogate) {
			lone += agreesUpToALoneSurrogate(t, c)
			continue
		}
		if utf8.Valid(c.File()) {
			valid = append(valid, c)
			continue
		}
		err := loader{enc: utf8Only}.read(c.File(), nil, func(*core.Entry) error { return nil })
		if err == nil || !strings.Contains(err.Error(), "a byte that is not UTF-8") {
			t.Errorf("%q: utf-8 reads it, %v", c.File(), err)
		}
	}
	entries, refused := extracttest.CompareOracle(t, valid, loader{enc: utf8Only}.read, func(e *core.Entry) []string {
		return []string{string(e.Key), string(e.Value)}
	})
	// The corpus must hold both outcomes in number, or it compares little.
	if entries+lone < extracttest.OracleCases/4 || refused < extracttest.OracleCases/40 {
		t.Errorf("the corpus holds %d entries, %d before a lone surrogate, and %d refusals in files that are UTF-8", entries, lone, refused)
	}
	if testing.Verbose() {
		t.Logf("%d of %d files are UTF-8: %d entries, %d before a lone surrogate, %d refusals", len(valid), extracttest.OracleCases, entries, lone, refused)
	}
}

// holdsLoneSurrogate reports whether Java read a surrogate that no other
// pairs into the key or the value of entry. PropertiesOracle writes that
// char as an unpaired \ud800 to \udfff escape, which Go's json reads as
// U+FFFD, so the corpus holds U+FFFD for it. No piece of a generated file
// holds U+FFFD (TestPropertiesPiecesHoldNoReplacementCharacter): none holds
// the byte 0xEF, and no run of pieces spells a \uFFFD escape, since the only
// hex digit pieces are a and B. So in a file that is UTF-8 a U+FFFD in an
// entry is such a surrogate. A piece that broke either would fail closed: the
// compare would demand a refusal where errata reads a value.
func holdsLoneSurrogate(entry []string) bool {
	return slices.ContainsFunc(entry, func(s string) bool { return strings.Contains(s, "\uFFFD") })
}

// agreesUpToALoneSurrogate holds errata's read of c, a file that is UTF-8
// whose entries hold a lone surrogate, to Java's: errata refuses it, naming
// the escape, at the first entry that holds one, and reads every entry
// before it as Java does. It returns how many it read.
func agreesUpToALoneSurrogate(t *testing.T, c extracttest.OracleCase) int {
	t.Helper()
	var got [][]string
	err := loader{enc: utf8Only}.read(c.File(), nil, func(e *core.Entry) error {
		got = append(got, []string{string(e.Key), string(e.Value)})
		return nil
	})
	first := slices.IndexFunc(c.Entries, holdsLoneSurrogate)
	if err == nil || !strings.Contains(err.Error(), "escape is half a surrogate pair") || !slices.EqualFunc(got, c.Entries[:first], slices.Equal) {
		t.Errorf("%q: errata reads %q (%v), want %q and the refusal of a lone surrogate", c.Input, got, err, c.Entries[:first])
	}
	return len(got)
}

// No piece of a generated file holds the bytes of U+FFFD, which
// holdsLoneSurrogate takes for a surrogate Java read.
func TestPropertiesPiecesHoldNoReplacementCharacter(t *testing.T) {
	for _, p := range propertiesPieces {
		if strings.Contains(p, "\uFFFD") {
			t.Errorf("%q holds U+FFFD", p)
		}
	}
}
