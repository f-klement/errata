package evaltree

import "testing"

// Whatever text a path is, it parses or is refused without failing, and a
// path of names and indexes reads back from its Text to the same place.
func FuzzPath(f *testing.F) {
	f.Add("a.b[0]['c.d']")
	f.Add("a[?@.n == 'x'].v")
	f.Add("a[?@.n == -1.5e+3].v")
	f.Add("a[?@.n == null].v")
	f.Add(`["\"\\"]`)
	f.Fuzz(func(t *testing.T, text string) {
		sel, err := Parse(text)
		if err != nil {
			return
		}
		var segs []Seg
		for _, st := range sel.Steps {
			switch st.Kind {
			case Name:
				segs = append(segs, Seg{Name: st.Name})
			case Index:
				segs = append(segs, Seg{Index: st.Index, IsIndex: true})
			default:
				return
			}
		}
		back, err := Parse(Text(segs))
		if err != nil || len(back.Steps) != len(sel.Steps) {
			t.Fatalf("%q wrote %q, which reads %+v, %v", text, Text(segs), back.Steps, err)
		}
		for i := range back.Steps {
			if back.Steps[i] != sel.Steps[i] {
				t.Fatalf("%q wrote %q, whose step %d is %+v, not %+v", text, Text(segs), i, back.Steps[i], sel.Steps[i])
			}
		}
	})
}
