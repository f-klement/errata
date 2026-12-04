package proto

// bytesPerToken is k: a file may make at most max_bytes/k tokens and
// comments before emicklei/proto parses it. See docs/reference.md, proto,
// for the measurement it comes from (owner, 2026-11-20).
const bytesPerToken = 16

// maxDepth is how deeply a file may nest brackets, as errata's own readers
// allow (core.MaxDepth, which the plugin may not import). emicklei/proto
// calls itself once for each brace of a message, an enum or an option's
// value, and each bracket of a list in one.
const maxDepth = 1000

// joinShift sets what joining a file's text may cost: max_bytes <<
// joinShift, as the owner's rule derives a plugin's budgets from
// max_bytes (2026-11-20). emicklei/proto builds a name, a run of strings
// and an option's aggregate by adding each part to the text so far, which
// costs the run's parts times its bytes. See docs/reference.md, proto,
// for the measurements.
const joinShift = 4

// sortWeight is what each key of an option's aggregate costs beside its
// bytes: emicklei/proto sorts the keys below each level of an aggregate
// once for each level above them.
const sortWeight = 16

// bounded refuses toks, once lexed, when emicklei/proto would take time
// that grows faster than the file: when joining its runs and its
// aggregates' keys costs more than maxBytes << joinShift, or when it
// writes two minus signs or three labels in a row, which emicklei/proto
// reads by calling itself once for each and protoc refuses.
func (s *src) bounded(toks []token, maxBytes int64) error {
	c := &coster{src: s, toks: toks}
	limit := maxBytes << joinShift
	for i := 0; i < len(toks); {
		next, err := c.add(i)
		if err != nil {
			return err
		}
		if c.cost > limit {
			return s.errorf(toks[i].off, "the names, strings and option values up to here cost more than %d to join, %d for every byte of max_bytes, counting each run's parts times its bytes; raise max_bytes to read it", limit, 1<<joinShift)
		}
		i = next
	}
	return nil
}

// coster counts what joining a file's text costs emicklei/proto.
type coster struct {
	*src
	toks []token
	cost int64
	agg  []int64 // in an option's aggregate, the bytes of the keys of each brace open in it so far
	path int64   // the sum of agg
}

// symAt is the symbol token i is, or 0.
func (c *coster) symAt(i int) byte {
	if i < 0 || i >= len(c.toks) || c.toks[i].kind != tSymbol {
		return 0
	}
	return c.data[c.toks[i].off]
}

// add counts the token at i, or the run that starts there, and returns the
// index after it.
func (c *coster) add(i int) (int, error) {
	t := c.toks[i]
	switch {
	case c.symAt(i) == '-' && c.symAt(i+1) == '-':
		return i, c.errorf(t.off, "two minus signs in a row, which protoc refuses")
	case c.labels(i) >= 3:
		return i, c.errorf(t.off, "three labels in a row, which protoc refuses")
	case t.kind == tString:
		return c.run(i, c.isString), nil
	case t.kind == tIdent || c.symAt(i) == '.' || c.symAt(i) == '(':
		return c.run(i, c.joins), nil
	}
	c.brace(i)
	return i + 1, nil
}

// labels is how many labels follow one another from token i.
func (c *coster) labels(i int) int {
	n := 0
	for ; i+n < len(c.toks) && c.toks[i+n].kind == tIdent; n++ {
		switch c.text(c.toks[i+n]) {
		case "optional", "repeated", "required":
		default:
			return n
		}
	}
	return n
}

// joins reports whether token j goes on the name before it, as
// emicklei/proto joins one: a dot or a parenthesis, as in (my.ext).size,
// or a name after one of them.
func (c *coster) joins(j int) bool {
	t := c.toks[j]
	if t.kind == tIdent {
		return c.toks[j-1].kind != tIdent
	}
	b := c.data[t.off]
	return t.kind == tSymbol && (b == '.' || b == '(' || b == ')')
}

// isString reports whether token j is a string.
func (c *coster) isString(j int) bool { return c.toks[j].kind == tString }

// run counts the run of tokens from i on, the first and each after it
// that next takes: its parts times its bytes, a string in single quotes
// its bytes squared, since emicklei/proto reads it again token by token,
// and in an aggregate each key's depth times the bytes of the keys above
// it. It returns the index after the run.
func (c *coster) run(i int, next func(j int) bool) int {
	j := i
	for ; j < len(c.toks) && (j == i || next(j)); j++ {
		t := c.toks[j]
		if t.kind == tString && c.data[t.off] == '\'' {
			c.cost += int64(t.end-t.off) * int64(t.end-t.off)
		}
		if t.kind == tIdent && len(c.agg) > 0 {
			c.cost += int64(len(c.agg)) * (c.path + int64(t.end-t.off) + sortWeight)
		}
	}
	c.cost += int64(j-i) * int64(c.toks[j-1].end-c.toks[i].off)
	return j
}

// brace follows the braces of an option's aggregate at token i: one opens
// after = or inside an aggregate, keyed by the name before it.
func (c *coster) brace(i int) {
	switch {
	case c.symAt(i) == '{' && (len(c.agg) > 0 || c.symAt(i-1) == '='):
		key := c.key(i)
		c.agg = append(c.agg, key)
		c.path += key
	case c.symAt(i) == '}' && len(c.agg) > 0:
		c.path -= c.agg[len(c.agg)-1]
		c.agg = c.agg[:len(c.agg)-1]
	}
}

// key is the bytes of the key whose value the { at token i opens: the
// name before it, or before the colon before it; 0 for none.
func (c *coster) key(i int) int64 {
	j := i - 1
	if c.symAt(j) == ':' {
		j--
	}
	if j < 0 || c.toks[j].kind != tIdent {
		return 0
	}
	return int64(c.toks[j].end - c.toks[j].off)
}
