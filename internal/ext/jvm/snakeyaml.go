package jvm

import (
	"math"
	"regexp"
	"strconv"
	"strings"
)

// The YAML loaders of Spring Boot and of Log4j's YAML configuration type a
// plain scalar by YAML 1.1's rules, as SnakeYAML's Resolver does, and a
// property's value is then the Java object's string: yes and On are true,
// 010 is 8, 0x1F is 31, 1_000 is 1000, 1e3 is 1000.0 and 1:20 is 80
// (sexagesimal), where errata's YAML reader keeps the text. Spring Boot
// takes the timestamp resolver out (OriginTrackedYamlLoader), so a date stays
// text. These are SnakeYAML 2's patterns (org.yaml.snakeyaml.resolver.Resolver).
var (
	yamlBool  = regexp.MustCompile(`^(?:yes|Yes|YES|no|No|NO|true|True|TRUE|false|False|FALSE|on|On|ON|off|Off|OFF)$`)
	yamlInt   = regexp.MustCompile(`^(?:[-+]?0b_*[0-1]+[0-1_]*|[-+]?0_*[0-7]+[0-7_]*|[-+]?(?:0|[1-9][0-9_]*)|[-+]?0x_*[0-9a-fA-F]+[0-9a-fA-F_]*|[-+]?[1-9][0-9_]*(?::[0-5]?[0-9])+)$`)
	yamlFloat = regexp.MustCompile(`^(?:[-+]?(?:\.[0-9]+|[0-9_]+(?:\.[0-9_]*)?)(?:[eE][-+]?[0-9]+)?|[-+]?[0-9][0-9_]*(?::[0-5]?[0-9])+\.[0-9_]*|[-+]?\.(?:inf|Inf|INF)|\.(?:nan|NaN|NAN))$`)
	yamlNull  = regexp.MustCompile(`^(?:~|null|Null|NULL|)$`)
)

// firstOf reports whether text starts with one of chars, as SnakeYAML looks
// up a plain scalar's resolvers by its first character.
func firstOf(text, chars string) bool { return text != "" && strings.IndexByte(chars, text[0]) >= 0 }

// yamlMerge is the plain scalar SnakeYAML types as a merge key wherever it
// stands, and fails to construct as anything else.
const yamlMerge = "<<"

// yaml11 says whether a plain scalar of the file's text loads, through
// YAML 1.1's types and Java's toString, as the text the file wrote; a null
// loads as the empty string, as Spring Boot's loader makes it. known is
// false for a number the plugin does not convert as Java would, such as an
// integer past a long.
func yaml11(text string) (written, known bool) {
	switch {
	case yamlNull.MatchString(text):
		return text == "", true
	case text == yamlMerge:
		return false, false
	}
	for _, t := range yamlTypes {
		if firstOf(text, t.first) && t.re.MatchString(text) {
			out, known := t.text(text)
			return known && out == text, known
		}
	}
	return true, true
}

// yamlTypes are the types SnakeYAML resolves a plain scalar to besides
// null, in its order: the first characters that can start one, its
// pattern, and the text Java gives its value.
var yamlTypes = []struct {
	first string
	re    *regexp.Regexp
	text  func(string) (string, bool)
}{
	{"yYnNtTfFoO", yamlBool, func(t string) (string, bool) { return strconv.FormatBool(yamlTrue(t)), true }},
	{"-+0123456789", yamlInt, yamlInteger},
	{"-+0123456789.", yamlFloat, yamlDouble},
}

func yamlTrue(text string) bool {
	switch strings.ToLower(text) {
	case "yes", "true", "on":
		return true
	}
	return false
}

// yamlInteger is the decimal text of an integer scalar, as SnakeYAML's
// ConstructYamlInt reads it into an Integer, a Long or a BigInteger and
// Java prints each. A sexagesimal one is 60 to each step.
func yamlInteger(text string) (string, bool) {
	s := strings.ReplaceAll(text, "_", "")
	neg := strings.HasPrefix(s, "-")
	s = strings.TrimLeft(s, "+-")
	base := 10
	switch {
	case strings.HasPrefix(s, "0b"):
		s, base = s[2:], 2
	case strings.HasPrefix(s, "0x"):
		s, base = s[2:], 16
	case strings.Contains(s, ":"):
		return sexagesimal(s, neg)
	case len(s) > 1 && s[0] == '0':
		s, base = s[1:], 8
	}
	n, err := strconv.ParseInt(s, base, 64)
	if err != nil {
		return "", false
	}
	if neg {
		n = -n
	}
	return strconv.FormatInt(n, 10), true
}

func sexagesimal(s string, neg bool) (string, bool) {
	// SnakeYAML sums the parts into an int, so the plugin claims only a
	// sum an int holds.
	var n int64
	for _, part := range strings.Split(s, ":") {
		d, err := strconv.ParseInt(part, 10, 64)
		if err != nil || n > math.MaxInt32/60 {
			return "", false
		}
		n = n*60 + d
	}
	if n > math.MaxInt32 {
		return "", false
	}
	if neg {
		n = -n
	}
	return strconv.FormatInt(n, 10), true
}

// yamlDouble is the text Java's Double.toString gives a float scalar, as
// SnakeYAML's ConstructYamlFloat reads it into a Double. A sexagesimal float
// is left to Java alone: the plugin does not claim its text.
func yamlDouble(text string) (string, bool) {
	s := strings.ReplaceAll(text, "_", "")
	switch strings.ToLower(strings.TrimLeft(s, "+-")) {
	case ".inf":
		if strings.HasPrefix(s, "-") {
			return "-Infinity", true
		}
		return "Infinity", true
	case ".nan":
		return "NaN", true
	}
	if strings.Contains(s, ":") {
		return "", false
	}
	f, err := strconv.ParseFloat(s, 64)
	if err != nil || math.IsInf(f, 0) {
		return "", false
	}
	return javaDouble(f), true
}

// javaDouble is Double.toString(f) as Java 19 and later write it: the
// shortest digits that read back as f, as decimal digits with a point
// for a magnitude from 10^-3 up to 10^7, else as d.dddE±n; and at least
// one digit after the point.
func javaDouble(f float64) string {
	if f == 0 {
		if math.Signbit(f) {
			return "-0.0"
		}
		return "0.0"
	}
	sign := ""
	if f < 0 {
		sign, f = "-", -f
	}
	// e is the shortest digits and the exponent: d.ddde±x.
	e := strconv.FormatFloat(f, 'e', -1, 64)
	mant, exp, _ := strings.Cut(e, "e")
	x, _ := strconv.Atoi(exp)
	digits := strings.Replace(mant, ".", "", 1)
	if f >= 1e-3 && f < 1e7 {
		return sign + plainDecimal(digits, x)
	}
	frac := digits[1:]
	if frac == "" {
		frac = "0"
	}
	return sign + digits[:1] + "." + frac + "E" + strconv.Itoa(x)
}

// plainDecimal is digits, the first of them at 10^x, as decimal text with a
// point and at least one digit on each side of it.
func plainDecimal(digits string, x int) string {
	if x < 0 {
		return "0." + strings.Repeat("0", -x-1) + digits
	}
	if len(digits) <= x+1 {
		return digits + strings.Repeat("0", x+1-len(digits)) + ".0"
	}
	return digits[:x+1] + "." + digits[x+1:]
}
