package provider

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strconv"
)

// Span is where a node of a JSON document is written in its bytes: from
// Start up to End, its first byte and one past its last.
type Span struct {
	Start, End int
}

// Spans are the spans in data, which must hold one JSON value and nothing
// else, of the nodes marks name, each an RFC 6901 pointer, in the order of
// marks. A pointer that is not RFC 6901, that names no node or a member
// whose key the object holds twice, and data that is not one JSON value,
// are an error. Go's decoder refuses a value nested more than 10000 deep,
// so the walk recurses no deeper.
func Spans(data []byte, marks []string) ([]Span, error) {
	w := spanWalker{data: data, dec: json.NewDecoder(bytes.NewReader(data)), want: make(map[string][]int, len(marks))}
	w.dec.UseNumber()
	for i, m := range marks {
		if _, err := tokensOf(m); err != nil {
			return nil, err
		}
		w.want[m] = append(w.want[m], i)
	}
	w.spans = make([]Span, len(marks))
	w.seen = make([]bool, len(marks))
	if err := w.value(""); err != nil {
		return nil, fmt.Errorf("the document is no JSON value: %w", err)
	}
	if _, err := w.dec.Token(); !errors.Is(err, io.EOF) {
		return nil, errors.New("the document holds more than one JSON value")
	}
	for i, m := range marks {
		if !w.seen[i] {
			return nil, fmt.Errorf("the pointer %s names no node of the document", strconv.Quote(m))
		}
	}
	return w.spans, nil
}

// spanWalker reads a document's tokens in order and keeps the span of
// each node whose pointer want holds, by the indexes of marks that name
// it.
type spanWalker struct {
	data  []byte
	dec   *json.Decoder
	want  map[string][]int
	spans []Span
	seen  []bool
}

// value reads the node at ptr and its children.
func (w *spanWalker) value(ptr string) error {
	start := w.next()
	tok, err := w.dec.Token()
	if err != nil {
		return err
	}
	switch tok {
	case json.Delim('{'):
		err = w.members(ptr)
	case json.Delim('['):
		err = w.elements(ptr)
	}
	if err != nil {
		return err
	}
	return w.keep(ptr, Span{Start: start, End: int(w.dec.InputOffset())})
}

// members reads the members of an object at ptr up to its closing brace.
func (w *spanWalker) members(ptr string) error {
	for w.dec.More() {
		key, err := w.dec.Token()
		if err != nil {
			return err
		}
		if err := w.value(ptr + "/" + escape(key.(string))); err != nil {
			return err
		}
	}
	_, err := w.dec.Token()
	return err
}

// elements reads the elements of an array at ptr up to its closing
// bracket.
func (w *spanWalker) elements(ptr string) error {
	for i := 0; w.dec.More(); i++ {
		if err := w.value(ptr + "/" + strconv.Itoa(i)); err != nil {
			return err
		}
	}
	_, err := w.dec.Token()
	return err
}

// keep records span for each mark that names ptr, and refuses a pointer
// that names a second node: a key the object holds twice.
func (w *spanWalker) keep(ptr string, span Span) error {
	for _, i := range w.want[ptr] {
		if w.seen[i] {
			return fmt.Errorf("the pointer %s names a member whose key its object holds twice", strconv.Quote(ptr))
		}
		w.spans[i], w.seen[i] = span, true
	}
	return nil
}

// next is the offset of the next token in data: past the white space and
// the separators the decoder has not yet read.
func (w *spanWalker) next() int {
	at := int(w.dec.InputOffset())
	for at < len(w.data) && bytes.IndexByte([]byte(" \t\r\n:,"), w.data[at]) >= 0 {
		at++
	}
	return at
}
