package autotools

import (
	"bytes"
	"slices"
	"strconv"
)

// m4 reads a name only from text it reads: the file's bytes, text left
// once quotes are taken off, and text a macro's expansion hands back,
// with each parameter replaced by its argument. The scanner reads the
// first. The second can join pieces such as [m4_def][ine] into a name; the
// third can join an expansion with the text after it (afterCall) or a
// parameter with the text around it. A view is the file with every quote
// taken off, so each name m4 could join from pieces is a run of name
// bytes in it, and check refuses each such name that could matter.

// maxCuts is how many pieces a name in the view may join, which bounds
// the work check does on each.
const maxCuts = 16

// view is the file with every quote taken off, and the comments and dnl
// lines outside quotes, which m4 never reads again, dropped: its bytes,
// and each byte's offset in the file.
type view struct {
	text []byte
	at   []int
}

// newView is data's view.
func newView(data []byte) view {
	var v view
	depth := 0
	for i := 0; i < len(data); {
		i = v.step(data, i, &depth)
	}
	return v
}

// step adds what stands at i to the view and returns the offset after it.
// depth is how deep quotes nest at i, which step moves past a quote.
func (v *view) step(data []byte, i int, depth *int) int {
	switch c := data[i]; {
	case c == '[':
		*depth++
	case c == ']':
		*depth = max(*depth-1, 0)
	case *depth == 0 && c == '#':
		return commentEnd(data, i)
	case *depth == 0 && isNameStart(c):
		return v.topName(data, i)
	default:
		v.add(c, i)
	}
	return i + 1
}

// commentEnd is the offset of the LF that ends the comment at i, which
// the view keeps so that the text on both sides stays apart, or the end of
// data.
func commentEnd(data []byte, i int) int {
	if j := bytes.IndexByte(data[i:], '\n'); j >= 0 {
		return i + j
	}
	return len(data)
}

// topName adds the name at i, outside quotes, and returns the offset after
// it: after the line's end for dnl, which drops its line with the line end.
func (v *view) topName(data []byte, i int) int {
	j := nameEnd(data, i, len(data))
	if string(data[i:j]) == "dnl" {
		return lineEnd(data, j, len(data))
	}
	for k := i; k < j; k++ {
		v.add(data[k], k)
	}
	return j
}

func (v *view) add(c byte, at int) {
	v.text = append(v.text, c)
	v.at = append(v.at, at)
}

// check refuses a view where m4 could read a name the scanner does not
// see and known reports may matter, a call the scanner does not see, or a
// parameter m4 joins with text.
func (v view) check(known func(string) bool) error {
	for i := 0; i < len(v.text); {
		var err error
		switch c := v.text[i]; {
		case isNameStart(c):
			j := nameEnd(v.text, i, len(v.text))
			err = v.checkName(i, j, known)
			i = j
		case isParam(v.text, i):
			err = v.checkParam(i)
			i++
		default:
			i++
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// checkName refuses the name from i to j of the view when it joins pieces
// of the file and one of them, or a name m4 can join from them, is known;
// or when quotes stand between it and a ( after it, which m4 can take off
// to make a call.
func (v view) checkName(i, j int, known func(string) bool) error {
	if j < len(v.text) && v.text[j] == '(' && v.cut(j) {
		return errorAt(v.at[i], "%s with quotes between it and (: once m4 takes them off it reads a call errata does not see", v.text[i:j])
	}
	bounds := []int{i}
	for k := i + 1; k < j; k++ {
		if v.cut(k) {
			bounds = append(bounds, k)
		}
	}
	if len(bounds) == 1 {
		return nil
	}
	if len(bounds) > maxCuts {
		return errorAt(v.at[i], "m4 can join a name from more than %d quoted pieces here", maxCuts)
	}
	bounds = append(bounds, j)
	return v.checkPieces(bounds, known)
}

// checkPieces refuses the name whose pieces lie between bounds when one
// piece or a name m4 can join from several is known.
func (v view) checkPieces(bounds []int, known func(string) bool) error {
	for x := range bounds {
		for _, y := range bounds[x+1:] {
			if n := string(v.text[bounds[x]:y]); known(n) {
				return errorAt(v.at[bounds[x]], "m4 can join %s from the quoted pieces of %s, or read it next to them, where errata does not see it", n, v.text[bounds[0]:bounds[len(bounds)-1]])
			}
		}
	}
	return nil
}

// cut reports whether the view's byte at k stands apart in the file from
// the one before it: a quote, a comment or a dnl line lies between them.
func (v view) cut(k int) bool { return v.at[k] != v.at[k-1]+1 }

// checkParam refuses the parameter at i, such as $1, when a name byte
// stands before it or a name byte, a ( or another parameter after it:
// m4 puts the argument there before it reads the body, and joins it with
// that text into a name or a call errata does not see.
func (v view) checkParam(i int) error {
	j := v.paramEnd(i)
	before := i > 0 && isNameByte(v.text[i-1])
	if before || v.joinsAt(j) {
		return errorAt(v.at[i], "the parameter %s stands against text m4 joins it with once a macro's body puts its argument there", strconv.Quote(string(v.text[i:j])))
	}
	return nil
}

// paramEnd is the offset after the parameter at i: after its digits, or
// after its @ or *.
func (v view) paramEnd(i int) int {
	j := i + 2
	for isDigit(v.text[i+1]) && j < len(v.text) && isDigit(v.text[j]) {
		j++
	}
	return j
}

// joinsAt reports whether text at j joins with a parameter's argument
// before it: a name byte, a ( or another parameter.
func (v view) joinsAt(j int) bool {
	return j < len(v.text) && (isNameByte(v.text[j]) || v.text[j] == '(' || isParam(v.text, j))
}

// isParam reports whether a parameter of a macro's body other than $#
// starts at i of text: $ and a digit, @ or *.
func isParam(text []byte, i int) bool {
	return text[i] == '$' && i+1 < len(text) && (isDigit(text[i+1]) || text[i+1] == '@' || text[i+1] == '*')
}

func isDigit(c byte) bool { return '0' <= c && c <= '9' }

// known reports whether name may matter to what the file defines or calls
// if m4 read it where the scanner does not: a name the file defines, one
// in a reserved namespace, or a builtin.
func (s *scanner) known(name string) bool {
	return s.defined[name] || hasPrefix(name, reservedPrefixes) || slices.Contains(m4Builtins, name)
}
