package htmlparse

import (
	"fmt"

	"github.com/f-klement/errata/internal/extract/core"
)

// nest follows the elements open in a block of HTML, from its start, as a
// browser's tree builder follows them, so that a pre, a listing and, when
// the scanner follows headings, a heading each end where a browser ends
// them: at their own end tag, at the end tag of an element open around or
// inside them, or, for a heading, at the start of the next one. An end tag
// closes the nearest element of its name in scope and every one above it;
// the start of a p's closer, a heading, a list item, a table, a row, a
// cell, a table section or an option closes what a browser closes; html,
// head and body are always open and none of their tags closes anything.
// When the scanner reads several blocks, each read as alone, an element
// may have opened outside the block, in the Markdown around it: an end tag
// of an element the block does not hold, which may close a pre or a
// heading open, is refused rather than guessed (NestError). In one file of
// HTML such a tag closes nothing, as in a browser. Each element costs a
// constant: the indexes below are stacks kept as the elements open and
// close, and at most core.MaxDepth elements are open.
type nest struct {
	headings bool
	// inert is whether the nest follows a template's content, of which
	// nothing is read, so that no pre or heading in it is watched.
	inert bool
	// work is the elements and entries a rebuild touched (adopt), which the
	// scanner charges as tokens and sets back to 0.
	work int
	// standardOnly is whether a rebuild took a fourth formatting element
	// off the stack, where x/net leaves it (adopt), and rebuilds how many
	// rebuilds the nest followed.
	standardOnly bool
	rebuilds     int
	// xnet is whether the nest follows x/net v0.64.0 where standardOnly
	// says it is not the standard (Scanner.FollowXNetAdoption), and
	// movedText whether, so, text came while an element x/net's way kept
	// was open (Scanner.XNetMovesText).
	xnet, movedText bool
	// searched is the entries of afe the searches for a formatting
	// element looked at (push, afeLast), which stop at the last marker:
	// the tests count it, as a cost a clock cannot make flaky.
	searched int
	// outside is whether elements may have opened before the block, and
	// quirks whether the document is in a browser's quirks mode, which
	// the page's first doctype sets (doctypeQuirks).
	outside, quirks bool
	// ignored is whether the last tag opened and closed nothing, as a
	// browser ignores a stray end tag; </p> and </br> make an element.
	// closedLine is whether it closed an element a browser starts a line
	// at, as </listing> closes a div open inside it.
	ignored, closedLine bool
	stack               []string
	// pre and heads count the pre or listing elements and the headings
	// open, veiled the elements open that veil their text (drawn.go).
	pre, heads, veiled int
	// drawn holds, for each element of stack, what a browser draws of it
	// (drawn.go).
	drawn []draw
	// pos holds, for each name, the indexes in stack of its elements and
	// the name's kind, found once; open, for each element of stack, its
	// name's entry. The rest are indexes of the elements of a kind, each
	// in order.
	pos      map[string]*opened
	open     []*opened
	bounds   []int // the elements that end a scope (scopeEnds)
	buttons  []int // those and button, which end a p's scope
	specials []int // the elements of special
	notADP   []int // the special elements but address, div and p, where a list item's search stops
	heading  []int
	tabular  []int // table, td, th and caption
	sections []int // tbody, thead and tfoot
	htmls    []int // the HTML elements, where an end tag in foreign content stops (foreign.go)
	// afe is the browser's list of active formatting elements, which it
	// reopens after a block's end closed them: each formatting element,
	// with its index in stack while open and -1 once closed so, and a
	// marker, at -2, for each cell, caption and object open. A search of
	// it for a formatting element, as push's Noah's Ark clause and afeLast
	// make, counts each entry it looks at in searched, which the tests hold.
	afe []afeEntry
	// afeAt is, for each element of stack, the index in afe of its entry,
	// or -1, so that closing one costs a constant.
	afeAt []int
}

// opened is the indexes in stack of the elements of one name, and the
// kind of element the name is.
type opened struct {
	at []int
	// kinded is whether the elements are on one of nest's kind stacks
	// (kinds), line whether LineTag holds, and marker whether each puts a
	// marker in the list of active formatting elements.
	kinded, line, marker bool
}

// posOf is the indexes in stack of the elements of name, in order.
func (n *nest) posOf(name string) []int {
	if e := n.pos[name]; e != nil {
		return e.at
	}
	return nil
}

type afeEntry struct {
	name string
	at   int
}

func (n *nest) reset() {
	for len(n.stack) > 0 {
		n.pop()
	}
	n.afe = n.afe[:0]
}

// afeLast is the index in afe of the last element of name after the last
// marker, or -1.
func (n *nest) afeLast(name string) int {
	for j := len(n.afe) - 1; j >= 0 && n.afe[j].at != -2; j-- {
		n.searched++
		if n.afe[j].name == name {
			return j
		}
	}
	return -1
}

// afeRemove removes entry j of afe.
func (n *nest) afeRemove(j int) {
	if at := n.afe[j].at; at >= 0 {
		n.afeAt[at] = -1
	}
	n.afe = append(n.afe[:j], n.afe[j+1:]...)
	for m := j; m < len(n.afe); m++ {
		if at := n.afe[m].at; at >= 0 {
			n.afeAt[at] = m
		}
	}
}

// reconstruct reopens, as a browser does before text and before most
// inline start tags, the formatting elements a block's end closed after
// the last marker, in their order: the HTML standard's reconstruction of
// the active formatting elements. It returns a refusal past the depth
// limit, or "".
func (n *nest) reconstruct() string {
	k := len(n.afe)
	if k == 0 || n.afe[k-1].at != -1 {
		return "" // the last is a marker or open: nothing to reopen
	}
	j := k - 1
	for j > 0 && n.afe[j-1].at == -1 {
		j--
	}
	for ; j < k; j++ {
		if len(n.stack) >= core.MaxDepth {
			return tooDeep
		}
		n.afe[j].at = n.pushElement(n.afe[j].name)
		n.afeAt[n.afe[j].at] = j
	}
	return ""
}

// reconstructs reports whether a start tag of name reopens the formatting
// elements first, as a browser's "in body" mode does for inline elements
// and the few special ones the standard names, but not for a block.
func reconstructs(name string) bool {
	return !special[name] && !isHeading(name) || reopenFirst[name]
}

// reopenFirst are the special elements whose start tags reconstruct.
var reopenFirst = set(`applet marquee object area br embed img keygen wbr input select button xmp`)

// watching reports whether a pre or a followed heading is open.
func (n *nest) watching() bool { return !n.inert && (n.pre > 0 || n.headings && n.heads > 0) }

// formattingEnd follows the end tag of a formatting element in afe, entry
// j, as the adoption agency does, in its order: one closed by a block's end
// leaves the list; one out of scope, past a table or a cell, stays and the
// tag is ignored; one open with no special element inside it closes; one
// with a special element open inside it the browser rebuilds around that
// block, which errata does not follow, and refuses inside a pre or a
// heading, where the rebuild could move text. It returns a refusal or "".
func (n *nest) formattingEnd(name string, j int) string {
	at := n.afe[j].at
	switch {
	case at < 0:
	case n.last(n.bounds) > at:
		return "" // out of scope, past a table or a cell: a browser ignores it
	case n.last(n.specials) > at:
		if n.watching() {
			return fmt.Sprintf("</%s> ends a formatting element around a block still open inside it, which a browser rebuilds in a way errata does not follow; close the elements in order; %s", name, core.OtherWay)
		}
		// Outside them the rebuild moves no text errata reads, but what it
		// leaves open decides what follows, an svg among it (adopt).
		n.adopt(j)
		return ""
	default:
		n.popThrough(at)
	}
	n.afeRemove(n.afeLast(name))
	return ""
}

// start follows a start tag of name, which opens an element unless opens
// is false, for a void element or a self closing one inside svg or math.
// It returns a refusal, or "".
func (n *nest) start(name string, opens bool) string {
	n.closedLine = false
	n.ignored = alwaysOpen[name]
	if n.ignored {
		return ""
	}
	n.closeP(name)
	if err, ignored := n.closeFor(name); err != "" || ignored {
		return err
	}
	if reconstructs(name) {
		if err := n.reconstruct(); err != "" {
			return err
		}
	}
	return n.openElement(name, opens)
}

// closeP follows a start tag of name that closes a p open in its scope,
// as closesP lists them; in quirks mode a table opens in a p.
func (n *nest) closeP(name string) {
	if closesP[name] && (name != "table" || !n.quirks) {
		if i := n.last(n.posOf("p")); i > n.last(n.buttons) {
			n.popThrough(i)
		}
	}
}

// closeFor closes what the start tag of name ends before it opens, one
// helper for each group of tags. It returns a refusal, or "", and whether
// a browser ignores the tag.
func (n *nest) closeFor(name string) (string, bool) {
	switch name {
	case "h1", "h2", "h3", "h4", "h5", "h6":
		return n.startHeading(), false
	case "a":
		return n.startLink(), false
	case "li", "dd", "dt":
		n.closeItem(name)
	case "table":
		n.closeTable()
	case "td", "th", "tr", "tbody", "thead", "tfoot", "caption", "col", "colgroup":
		return "", n.ignoresTablePart(name)
	case "option", "optgroup", "hr":
		n.closeOption(name)
	case "button":
		n.closeButton()
	case "select", "input":
		return "", n.closeSelect(name) // a select in a select: ignored, once the first is closed
	}
	return "", false
}

// openElement opens an element of name, unless opens is false, and refuses one
// past core.MaxDepth.
func (n *nest) openElement(name string, opens bool) string {
	switch {
	case !opens:
	case len(n.stack) >= core.MaxDepth:
		return tooDeep
	default:
		n.push(name)
	}
	return ""
}

// startHeading follows a heading's start tag, which ends a heading on top.
// It refuses one that opens inside a heading still open further down.
func (n *nest) startHeading() string {
	if isHeading(n.top()) {
		n.pop()
	} else if n.headings && len(n.heading) > 0 {
		return nestedHeading
	}
	return ""
}

// nestedHeading is startHeading's refusal, which the scanner holds while
// a frameset may still take the page (Scanner.hold).
const nestedHeading = "a heading opens inside a heading still open, which errata does not read; end the heading first; " + core.OtherWay

// tooDeep is the refusal of an element past core.MaxDepth. It is a bound,
// which the scanner never holds (Scanner.hold): the element it keeps out
// may be an svg that keeps a later frameset foreign in a browser.
var tooDeep = fmt.Sprintf("nested more than %d levels deep, the limit; %s", core.MaxDepth, core.OtherWay)

// startLink follows a link's start tag. A link ends a link open, as the
// adoption agency does. One out of scope, past a table, the agency
// leaves, and a browser then takes it off the list and the stack,
// whatever it holds. It returns a refusal, or "".
func (n *nest) startLink() string {
	j := n.afeLast("a")
	if j < 0 {
		return ""
	}
	if at := n.afe[j].at; at >= 0 && n.last(n.bounds) > at {
		n.afeRemove(j)
		n.remove(at)
		return ""
	}
	return n.formattingEnd("a", j)
}

// closeItem follows the start tag of a list item of name, which ends an
// item of its kind open outside an address, a div or a p.
func (n *nest) closeItem(name string) {
	if i := n.last(n.notADP); i >= 0 && sameItem(n.stack[i], name) {
		n.popThrough(i)
	}
}

// ignoresTablePart follows the start tag of a table part (tablePart), and
// reports whether a browser ignores it, as it does outside a table.
func (n *nest) ignoresTablePart(name string) bool {
	if !n.tablePart(name) {
		n.ignored = true
		return true
	}
	return false
}

// tablePart clears what a table part's start tag closes, as a browser's
// table modes do: a cell or a caption open, then everything above the row
// for a cell, above the section for a row, above the table for a section,
// a caption, a col or a colgroup. In a cell, each of these start tags
// closes the cell and is read again in the row, as the HTML standard's
// "in cell" mode reads caption, col, colgroup, tbody, td, tfoot, th, thead
// and tr. It reports false outside a table, where a browser ignores the
// tag.
func (n *nest) tablePart(name string) bool {
	t := n.last(n.posOf("table"))
	if t < 0 {
		return false
	}
	if i := n.last(n.tabular); n.stack[i] != "table" {
		n.popThrough(i) // the cell or caption open in this table
	}
	keep := n.partParent(name, t)
	n.popThrough(keep + 1)
	n.openImplied(name, keep == t)
	return true
}

// partParent is the index of the element a table part of name goes in,
// in the table at index t: the row open for a cell, the section open for
// a row, which first ends a row open, and the table for the rest.
func (n *nest) partParent(name string, t int) int {
	keep := t
	switch name {
	case "td", "th":
		if r := n.last(n.posOf("tr")); r > t {
			keep = r
		}
	case "tr":
		if r := n.last(n.posOf("tr")); r > t {
			n.popThrough(r)
		}
		if sec := n.last(n.sections); sec > t {
			keep = sec
		}
	}
	return keep
}

// openImplied opens what a table part of name needs around it: a row
// goes in a section and a cell in a row, so a browser opens the tbody,
// when the part goes in the table itself (inTable), and the tr a page
// leaves out, which </tbody> and </tr> close.
func (n *nest) openImplied(name string, inTable bool) {
	cell := name == "td" || name == "th"
	if (name == "tr" || cell) && inTable {
		n.push("tbody")
	}
	if cell && n.top() != "tr" {
		n.push("tr")
	}
}

// closeOption follows the start tag of an option, an optgroup or an hr,
// by the HTML standard's "in body" rules (13.2.6.4.7). With a select in
// scope each generates implied end tags, an option all but an optgroup's:
// a list item, a description term, a p or an option on top ends. With
// none, an option or an optgroup ends an option on top, and nothing else.
func (n *nest) closeOption(name string) {
	if i := n.last(n.posOf("select")); i >= 0 && i >= n.last(n.bounds) {
		for impliedEnd[n.top()] && (name != "option" || n.top() != "optgroup") {
			n.pop()
		}
		return
	}
	if name != "hr" && n.top() == "option" {
		n.pop()
	}
}

// closeButton follows a button's start tag, which ends a button in scope
// and everything opened inside it, a heading or a pre among them, as the
// HTML standard's "in body" mode does. FuzzBrowser found
// <button><h1><button>0 read as a heading of 0, where a browser closes the
// h1 with the first button and draws the 0 in the second.
func (n *nest) closeButton() {
	if i := n.last(n.posOf("button")); i > n.last(n.bounds) {
		n.popThrough(i)
	}
}

// closeTable follows a table's start tag: a table in a table outside a
// cell ends it.
func (n *nest) closeTable() {
	if i := n.last(n.tabular); i >= 0 && n.stack[i] == "table" {
		n.popThrough(i)
	}
}

// closeSelect follows the start tag of a select or an input, which ends a
// select in scope and everything opened in it, as the HTML standard's "in
// body" mode does (13.2.6.4.7). It reports whether the tag is a select's,
// which the standard then ignores: no element opens, and nothing reopens.
func (n *nest) closeSelect(name string) bool {
	i := n.last(n.posOf("select"))
	if i < 0 || i < n.last(n.bounds) {
		return false // no select, or one out of scope
	}
	n.popThrough(i)
	return name == "select"
}

// end follows an end tag of name, and returns a refusal, or "".
func (n *nest) end(name string) string {
	n.closedLine = false
	depth := len(n.stack)
	defer func() { n.ignored = len(n.stack) == depth && name != "p" && name != "br" }()
	if j := n.afeLast(name); formatting[name] && j >= 0 {
		return n.formattingEnd(name, j)
	}
	i := n.last(n.posOf(name))
	if isHeading(name) {
		i = n.last(n.heading)
	}
	return n.endAt(name, i)
}

// endAt follows an end tag of name whose last element open, or heading
// for a heading's, is at index i, or -1. It returns a refusal, or "".
func (n *nest) endAt(name string, i int) string {
	switch {
	case i >= 0 && !special[name] && !isHeading(name):
		if n.last(n.specials) <= i {
			n.popThrough(i)
		}
	case i >= 0:
		n.endScoped(name, i)
	default:
		return n.endOutside(name)
	}
	return ""
}

// endScoped follows the end tag of name, a special element or a heading,
// open at index i: it closes the element when no element that ends its
// scope is open above it.
func (n *nest) endScoped(name string, i int) {
	blocks := n.bounds
	switch {
	case name == "p":
		blocks = n.buttons
	case tableParts[name]:
		// A table's parts close in table scope, which only a table
		// ends: </table> closes the cell and the row open in it.
		blocks = n.posOf("table")
		if name == "table" {
			blocks = nil
		}
	}
	bound := n.last(blocks)
	if name == "li" { // list item scope: a list ends it too
		bound = max(bound, n.last(n.posOf("ul")), n.last(n.posOf("ol")))
	}
	if bound <= i {
		n.popThrough(i)
	}
}

// endOutside follows an end tag of name when no element of the name is
// open in the block. It refuses one that may end a pre or a heading open
// inside the block through an element opened before it.
func (n *nest) endOutside(name string) string {
	switch {
	case !n.outside || n.pre == 0 && (!n.headings || n.heads == 0):
		// No element of the name is open in the file, and a browser
		// ignores the tag; or none is open that the tag might end.
	case n.ignoresOutside(name):
	default:
		what := "pre"
		if n.pre == 0 {
			what = "heading"
		}
		return fmt.Sprintf("</%s> may end the %s open inside it through an element opened before the HTML block, which errata cannot tell from the block alone; end the %s first; %s",
			name, what, what, core.OtherWay)
	}
	return ""
}

// ignoresOutside reports whether a browser ignores an end tag of name, or
// inserts an empty p for </p>, whatever is open outside the block: an
// element of no special kind never closes a special one, a scope's end
// hides what lies beyond it, and an element that holds text alone or
// nothing is no ancestor.
func (n *nest) ignoresOutside(name string) bool {
	return name == "p" || alwaysOpen[name] || !special[name] && !isHeading(name) || len(n.bounds) > 0 || holdsNoElement(name)
}

// foreignOpen reports whether an element of svg or math is open: the
// stack holds more than its HTML elements.
func (n *nest) foreignOpen() bool { return len(n.htmls) < len(n.stack) }

// top is the element on top, or "".
func (n *nest) top() string {
	if len(n.stack) == 0 {
		return ""
	}
	return n.stack[len(n.stack)-1]
}

// last is the last index of idx, or -1.
func (n *nest) last(idx []int) int {
	if len(idx) == 0 {
		return -1
	}
	return idx[len(idx)-1]
}

// push opens an element of name, and enters a formatting element in the
// list of active formatting elements, or a marker.
func (n *nest) push(name string) {
	i := n.pushElement(name)
	switch {
	case formatting[name]:
		// The Noah's Ark clause: three alike after the last marker at most.
		var alike, first int
		for j := len(n.afe) - 1; j >= 0 && n.afe[j].at != -2; j-- {
			n.searched++
			if n.afe[j].name == name {
				alike, first = alike+1, j
			}
		}
		if alike >= 3 {
			n.afeRemove(first)
		}
		n.afeAt[i] = len(n.afe)
		n.afe = append(n.afe, afeEntry{name: name, at: i})
	case markers[name]:
		n.afe = append(n.afe, afeEntry{at: -2})
	}
}

// pushElement opens an element of name on the stack, and returns its index.
func (n *nest) pushElement(name string) int {
	i := len(n.stack)
	n.stack = append(n.stack, name)
	n.afeAt = append(n.afeAt, -1)
	e := n.pos[name]
	if e == nil {
		if n.pos == nil {
			n.pos = map[string]*opened{}
		}
		e = &opened{kinded: special[name] || isHeading(name) || namespace(name) == "", line: LineTag(name), marker: markers[name]}
		n.pos[name] = e
	}
	e.at = append(e.at, i)
	n.open = append(n.open, e)
	if e.kinded {
		for _, k := range n.kinds(name) {
			*k = append(*k, i)
		}
	}
	n.count(name, 1)
	n.drawn = append(n.drawn, n.drawOf(name))
	if n.drawn[i]&veils != 0 {
		n.veiled++
	}
	return i
}

func (n *nest) pop() {
	i := len(n.stack) - 1
	name := n.stack[i]
	n.stack = n.stack[:i]
	e := n.open[i]
	n.open = n.open[:i]
	e.at = e.at[:len(e.at)-1]
	if e.kinded {
		for _, k := range n.kinds(name) {
			*k = (*k)[:len(*k)-1]
		}
	}
	n.count(name, -1)
	if n.drawn[i]&veils != 0 {
		n.veiled--
	}
	n.drawn = n.drawn[:i]
	n.closedLine = n.closedLine || e.line
	if j := n.afeAt[i]; j >= 0 {
		n.afe[j].at = -1 // closed by a block's end: the browser reopens it
	}
	n.afeAt = n.afeAt[:i]
	if e.marker {
		for j := len(n.afe) - 1; j >= 0; j-- {
			if n.afe[j].at == -2 {
				n.afe = n.afe[:j]
				break
			}
		}
	}
}

// remove takes the element at index i, a link, off the stack, not one
// above it, each of which moves down one. A link is on no kind's stack
// (kinds) but htmls, and counts as no pre or heading. It costs the elements above i,
// each of which opened after the link, so each element moves once.
func (n *nest) remove(i int) {
	// No link is open above it: one opened later would have ended it
	// first, or opened past a marker and closed with it.
	e := n.open[i]
	e.at = e.at[:len(e.at)-1]
	n.stack = append(n.stack[:i], n.stack[i+1:]...)
	n.open = append(n.open[:i], n.open[i+1:]...)
	n.afeAt = append(n.afeAt[:i], n.afeAt[i+1:]...)
	n.drawn = append(n.drawn[:i], n.drawn[i+1:]...) // a link's: it veils nothing
	for j := i; j < len(n.stack); j++ {
		n.moveDown(j)
	}
	for _, k := range []*[]int{&n.bounds, &n.buttons, &n.specials, &n.notADP, &n.heading, &n.tabular, &n.sections, &n.htmls} {
		dropIndex(k, i)
	}
}

// moveDown moves the element now at index j, which was at j+1, in the
// index of its name and in the list of active formatting elements.
func (n *nest) moveDown(j int) {
	o := n.open[j]
	for m := len(o.at) - 1; m >= 0; m-- {
		if o.at[m] == j+1 {
			o.at[m] = j
			break
		}
	}
	if a := n.afeAt[j]; a >= 0 {
		n.afe[a].at = j
	}
}

// dropIndex takes the index i, a link removed, off the stack of a kind
// k, and moves each index above it down one.
func dropIndex(k *[]int, i int) {
	m := len(*k) - 1
	for ; m >= 0 && (*k)[m] > i; m-- {
		(*k)[m]--
	}
	if m >= 0 && (*k)[m] == i {
		*k = append((*k)[:m], (*k)[m+1:]...) // the link itself, an HTML element
	}
}

// popThrough pops the element at index i and every one above it.
func (n *nest) popThrough(i int) {
	for len(n.stack) > i {
		n.pop()
	}
}

// kinds are the index stacks an element of name is on.
func (n *nest) kinds(name string) []*[]int {
	out := n.blockKinds(name)
	if tabular[name] {
		out = append(out, &n.tabular)
	}
	if sections[name] {
		out = append(out, &n.sections)
	}
	if namespace(name) == "" {
		out = append(out, &n.htmls)
	}
	return out
}

// blockKinds are the stacks of kinds an element of name is on for the
// scopes it ends and the start tags that close it: bounds, buttons,
// specials, notADP and heading, in that order.
func (n *nest) blockKinds(name string) []*[]int {
	var out []*[]int
	if scopeEnds[name] {
		out = append(out, &n.bounds, &n.buttons)
	} else if name == "button" {
		out = append(out, &n.buttons)
	}
	sp := special[name] || isHeading(name)
	if sp {
		out = append(out, &n.specials)
	}
	if sp && !addressDivP[name] {
		out = append(out, &n.notADP)
	}
	if isHeading(name) {
		out = append(out, &n.heading)
	}
	return out
}

// tabular are the elements on the stack tabular: a table, and the cells
// and caption that hold a table's content.
var tabular = set(`table td th caption`)

// sections are the elements on the stack sections: a table's sections.
var sections = set(`tbody thead tfoot`)

// addressDivP are the special elements left off the stack notADP.
var addressDivP = set(`address div p`)

// count moves the counts of pre elements and headings by d for name.
func (n *nest) count(name string, d int) {
	switch {
	case name == "pre" || name == "listing":
		n.pre += d
	case isHeading(name):
		n.heads += d
	}
}

// sameItem reports whether an open element of name ends at the start of a
// list item of item: li at li, dd or dt at dd or dt.
func sameItem(name, item string) bool {
	if item == "li" {
		return name == "li"
	}
	return name == "dd" || name == "dt"
}

// holdsNoElement reports whether an element of name holds no element: a
// void one, or one whose text the tokenizer reads raw.
func holdsNoElement(name string) bool { return void[name] || hidden[name] || name == "textarea" }

// isHeading reports whether name is h1 to h6.
func isHeading(name string) bool {
	return len(name) == 2 && name[0] == 'h' && name[1] >= '1' && name[1] <= '6'
}

// formatting are the HTML standard's formatting elements, which a browser
// keeps in its list of active formatting elements.
var formatting = set(`a b big code em font i nobr s small strike strong tt u`)

// markers are the elements that put a marker in that list.
var markers = set(`td th caption applet object marquee`)

// tableParts are the elements whose end tags close in table scope.
var tableParts = set(`table tbody thead tfoot tr td th`)

// alwaysOpen are the elements a browser holds open whatever their tags
// say: their start tags open nothing more and their end tags close
// nothing.
var alwaysOpen = set(`html head body`)

// closesP are the start tags that close a p open in its scope.
var closesP = set(`address article aside blockquote center details dialog dir div dl fieldset
	figcaption figure footer header hgroup main menu nav ol p search section summary ul h1 h2 h3 h4
	h5 h6 pre listing form plaintext table hr xmp li dd dt`)

// impliedEnd are the elements whose end tags a browser implies
// ("generate implied end tags", 13.2.6.3).
var impliedEnd = set(`dd dt li optgroup option p rb rp rt rtc`)

// scopeEnds are the elements that end an element's scope in a browser.
var scopeEnds = set(`applet caption html table td th marquee object select template`)

// special are the elements of the HTML standard's special category, but
// the headings, which isHeading names: no end tag of an element outside it
// closes one.
var special = set(`address applet area article aside base basefont bgsound blockquote body br
	button caption center col colgroup dd details dir div dl dt embed fieldset figcaption figure
	footer form frame frameset head header hgroup hr html iframe img input keygen li link listing
	main marquee menu meta nav noembed noframes noscript object ol p param plaintext pre script
	search section select source style summary table tbody td template textarea tfoot th thead
	title tr track ul wbr xmp`)
