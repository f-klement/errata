package core

import (
	"fmt"
	"strconv"
	"strings"
)

// numClass is the class of a number that Clojure's = keeps apart from the
// others: (= 42 42N) is true, while (= 1 1.0) and (= 1 1M) are false. A
// filter's literal is an integer when it is written with neither a . nor an
// e, and a float otherwise, as clojure.edn reads the same text.
type numClass uint8

// The classes of a number.
const (
	classInteger numClass = iota // a long or a BigInt: 42, 42N
	classFloat                   // a double: 1.5, 1e3
	classDecimal                 // a BigDecimal: 1.50M, 2M
)

// clojureNumberOf is the value of a number scalar of FormClojure, which an
// EDN reader wrote as EDN writes it: an integer with an optional N, a float
// with a . or an e, or either with M. The double is what Clojure's ==
// compares when a float takes part, ParseFloat's correctly rounded value as
// Java's Double.parseDouble and BigDecimal.doubleValue give it, an infinity
// past the double range included. Text of no such shape is no number, as
// numberOf reports it, and equals nothing.
func clojureNumberOf(text string) number {
	class := classInteger
	t := text
	switch {
	case strings.HasSuffix(t, "M"):
		class, t = classDecimal, t[:len(t)-1]
	case strings.HasSuffix(t, "N"):
		t = t[:len(t)-1]
		if strings.ContainsAny(t, ".eE") {
			return number{}
		}
	case strings.ContainsAny(t, ".eE"):
		class = classFloat
	}
	d, ok := parseDecimal(t)
	if !ok {
		return number{}
	}
	f, _ := strconv.ParseFloat(t, 64) // ErrRange leaves the infinity Java reads
	return number{d: d, ok: true, class: class, f: f}
}

// clojureEquals compares a number of FormClojure with l as Clojure does, and
// answers only where = and == agree: two numbers are = when they are of one
// class and ==, and == compares their doubles when either is a float and
// their exact values otherwise. Where = is false and == true, as for 1.50M
// against 1.5 or 42 against 42.0, which of the two the filter means is
// unclear, and the comparison refuses (unclearEqualityError).
func (l literal) clojureEquals(n *Node, v *number) (bool, error) {
	class := classInteger
	if l.float {
		class = classFloat
	}
	same := v.d == l.num
	if v.class == classFloat || class == classFloat {
		same = v.f == l.f
	}
	if same && v.class != class {
		return false, unclearEqualityError{n, l}
	}
	return same, nil
}

// unclearEqualityError is a filter's refusal to compare a Clojure number
// with a literal of another class that it equals by value: = says they
// differ and == says they are equal, so either answer would be one the
// language gives the other way.
type unclearEqualityError struct {
	n *Node
	l literal
}

func (e unclearEqualityError) Error() string {
	return fmt.Sprintf("a filter compares %s at line %d with %s, which Clojure's = finds unequal and == equal, since = keeps an integer, a float and an M decimal apart; compare an integer with an integer and a float with a float, or select the value itself", Quote(e.n.Text), e.n.Line, Quote(e.l.text))
}
