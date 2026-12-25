package terraform

import (
	"fmt"
	"slices"
	"strings"

	hclv2 "github.com/hashicorp/hcl/v2"
	hcljson "github.com/hashicorp/hcl/v2/json"

	"github.com/f-klement/errata/internal/ext/hcl"
	"github.com/f-klement/errata/internal/extract/core/lineend"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// parse is f's body: JSON when its name ends in .json, as Terraform reads
// a .tf.json file and a tfvars file of that name, and else HCL's native
// syntax through the hcl plugin, under that plugin's bounds. A file that
// does not parse, or that passes a bound, is an error naming the file and
// the line.
func parse(f wire.File, maxBytes int64) (hclv2.Body, error) {
	if !strings.HasSuffix(f.Path, jsonSuffix) {
		body, err := hcl.Parse(f, maxBytes)
		if err != nil {
			return nil, err
		}
		return body, nil
	}
	if err := jsonBounded(f, maxBytes); err != nil {
		return nil, err
	}
	parsed, diags := hcljson.Parse(f.Data, f.Path)
	if diags.HasErrors() {
		return nil, diagError(f, diags)
	}
	return parsed.Body, nil
}

// The bounds of a JSON file, which the hcl kind holds a native file to
// too: a token for every bytesPerToken bytes of max_bytes, maxDepth
// levels of nesting, since hcl/v2's JSON parser calls itself once for
// each with no limit of its own, and maxNumber bytes in a number, which
// cty reads into a big.Float in time that grows with the square of its
// length.
const (
	bytesPerToken = 16
	maxDepth      = 1000
	maxNumber     = 1000
)

// jsonBounded is an error naming the first bound f passes, counted in one
// pass over its bytes before it is parsed: a string counts one token, a
// run of a number's bytes one, and any other byte but a blank one. That is
// at least the tokens hcl/v2's JSON scanner makes, which makes none
// across two of these.
func jsonBounded(f wire.File, maxBytes int64) error {
	s := &jsonScan{f: f}
	for i := 0; i < len(f.Data); i++ {
		var err error
		if i, err = s.token(i); err != nil {
			return err
		}
	}
	if limit := maxBytes / bytesPerToken; s.tokens+1 > limit {
		return fmt.Errorf("%s: may make %d tokens, past the limit of %d, one for every %d bytes of max_bytes; raise max_bytes to read a file this dense", f.Path, s.tokens+1, limit, bytesPerToken)
	}
	return nil
}

// jsonScan is jsonBounded's count so far: the tokens and the brackets
// and braces open.
type jsonScan struct {
	f      wire.File
	tokens int64
	depth  int
}

// token counts the token that starts at byte i, and returns the offset
// of its last byte, or an error naming the bound it passes.
func (s *jsonScan) token(i int) (int, error) {
	data := s.f.Data
	c := data[i]
	switch {
	case strings.IndexByte(" \t\r\n", c) >= 0:
		return i, nil
	case c == '"':
		i = stringEnd(data, i)
	case strings.IndexByte("-0123456789", c) >= 0:
		end := numberEnd(data, i)
		if end-i > maxNumber {
			return i, fmt.Errorf("%s:%d: a number longer than %d bytes, the limit, since reading one takes time that grows with the square of its length", s.f.Path, lineend.Line(data, i), maxNumber)
		}
		i = end - 1
	case strings.IndexByte("{[", c) >= 0:
		if s.depth++; s.depth > maxDepth {
			return i, fmt.Errorf("%s:%d: nested more than %d levels deep, the limit, counting each bracket and brace", s.f.Path, lineend.Line(data, i), maxDepth)
		}
	case strings.IndexByte("}]", c) >= 0:
		s.depth = max(s.depth-1, 0)
	}
	s.tokens++
	return i, nil
}

// stringEnd is the offset of the quote that closes the string whose
// quote is at i, or the file's last byte when none does.
func stringEnd(data []byte, i int) int {
	for j := i + 1; j < len(data); j++ {
		switch data[j] {
		case '\\':
			j++
		case '"':
			return j
		}
	}
	return len(data) - 1
}

// numberEnd is the offset after the run of a number's bytes from i.
func numberEnd(data []byte, i int) int {
	j := i
	for j < len(data) && strings.IndexByte("0123456789+-.eE", data[j]) >= 0 {
		j++
	}
	return j
}

// diagError is the first error of diags, at the line errata counts for
// its place in f, or f's first line when it names none.
func diagError(f wire.File, diags hclv2.Diagnostics) error {
	d := diags[slices.IndexFunc(diags, func(d *hclv2.Diagnostic) bool { return d.Severity == hclv2.DiagError })]
	line := 1
	if d.Subject != nil && d.Subject.Filename == f.Path {
		line = lineOf(f, d.Subject.Start.Byte)
	}
	msg := d.Summary
	if d.Detail != "" {
		msg += ": " + d.Detail
	}
	return fmt.Errorf("%s:%d: %s", f.Path, line, msg)
}

// lineOf is the line, counted from 1 as errata counts lines, that holds
// byte off of f.
func lineOf(f wire.File, off int) int {
	return lineend.Line(f.Data, min(max(off, 0), len(f.Data)))
}
