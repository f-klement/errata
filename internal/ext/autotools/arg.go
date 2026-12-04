package autotools

// argText is an argument as m4 hands it to the macro: its text with one
// level of quotes taken off, each byte's offset in the file, and what in it
// m4 could change.
type argText struct {
	text []byte
	at   []int
	// brackets is whether a [ or ] is left in the text, a quote m4 takes
	// off when it reads the text again, as AC_INIT does, and automake,
	// which reads the trace, keeps.
	brackets bool
	// comment is whether a # outside quotes starts a comment, which m4
	// keeps in the argument with its line end.
	comment bool
	// unquoted is whether a name stands outside quotes. It may be a macro,
	// which m4 expands as it collects the arguments, and what it expands to
	// can hold a , or a ) that moves where every later argument starts.
	unquoted bool
}

// arg is the argument a spans.
func (s *scanner) arg(a span) argText {
	var t argText
	nest := 0
	for i := a.lo; i < a.hi; {
		c := s.data[i]
		switch {
		case c == '[':
			nest++
		case c == ']' && nest > 0:
			nest--
		case nest == 0:
			i = s.unquoted(&t, i, a.hi)
			continue
		}
		t.bracket(c, nest, i)
		i++
	}
	return t
}

// bracket adds c, a byte inside quotes or a quote, at the offset at, when
// it stays in the text: all but the outermost [ and ]. nest is the quotes'
// nesting after it.
func (t *argText) bracket(c byte, nest, at int) {
	outer := (c == '[' && nest == 1) || (c == ']' && nest == 0)
	if outer {
		return
	}
	t.brackets = t.brackets || c == '[' || c == ']'
	t.add(c, at)
}

// unquoted adds the byte or the name at i, outside quotes, and returns the
// offset after it. A name, a # that starts a comment and a ] that closes
// no quote are noted. A dnl and the rest of its line are dropped, as m4
// drops them while it collects the argument.
func (s *scanner) unquoted(t *argText, i, hi int) int {
	c := s.data[i]
	end := i + 1
	if isNameStart(c) {
		end = nameEnd(s.data, i, hi)
		if string(s.data[i:end]) == "dnl" {
			return lineEnd(s.data, end, hi)
		}
		t.unquoted = true
	}
	t.comment = t.comment || c == '#'
	t.brackets = t.brackets || c == ']'
	for j := i; j < end; j++ {
		t.add(s.data[j], j)
	}
	return end
}

func (t *argText) add(c byte, at int) {
	t.text = append(t.text, c)
	t.at = append(t.at, at)
}
