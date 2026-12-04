package yaml11

// String reports, for the plain scalar text, whether the loader holds it
// as a string of that text, as kubectl sends it to the API server, and ok
// whether it loads as one scalar at all. on, yes and 0b1 load, as a
// boolean and a number, and are no string; a: b and [a do not load, so a
// file that holds either as a scalar quoted it, and it is a string to
// every loader.
func String(text string) (kept, ok bool) {
	v, ok := load(text)
	if !ok {
		return false, false
	}
	s, isString := v.(string)
	return isString && s == text, true
}
