package cron

import "strings"

// The states of loadEnv, in the order it goes through them.
const (
	envNameStart = iota // the first byte of the name, which may be a quote
	envName
	envEquals // after the name, before the =
	envBlank  // after the =, before the value
	envValueStart
	envValue
	envEnd // after the value's closing quote: only blanks may follow
	envError
)

// envState is loadEnv's place in a line.
type envState struct {
	state       int
	quote       byte
	name, value strings.Builder
}

// loadEnv reads line, its blanks at the start cut, as an environment
// setting, name=value, as cronie's env.c, load_env, does: a name or a value
// may be quoted with ' or ", blanks may stand around the =, and an
// unquoted value loses the blanks at its end. It reports false for a line
// that is no setting, which cron then reads as a job. cronie reads a line
// that ends after its = as a setting of an empty value, and so does
// Debian's cron; Vixie cron 4.1 refuses it as a job, so no cron runs it.
func loadEnv(line string) (string, string, bool) {
	e := envState{}
	for i := 0; e.state != envError && i < len(line); {
		i = e.step(line, i)
	}
	ok := e.state == envEnd || e.state == envBlank || e.state == envValue && e.quote == 0
	value := e.value.String()
	if e.state == envValue {
		value = strings.TrimRight(value, cSpace)
	}
	return e.name.String(), value, ok
}

// cSpace are the bytes C's isspace takes.
const cSpace = " \t\n\v\f\r"

// step reads line from i in the state e is in, and returns where to go on.
func (e *envState) step(line string, i int) int {
	c := line[i]
	switch e.state {
	case envNameStart, envValueStart:
		e.state++
		if c == '\'' || c == '"' {
			e.quote = c
			return i + 1
		}
		return i
	case envName, envValue:
		return e.text(c, i)
	case envEquals:
		e.equals(c)
		return i + 1
	}
	// envBlank and envEnd: blanks go by, anything else moves on.
	if isSpace(c) {
		return i + 1
	}
	e.state++
	return i
}

// equals reads c after the name: the = moves on to the value, a blank
// goes by, and anything else makes the line no setting.
func (e *envState) equals(c byte) {
	if c == '=' {
		e.state, e.quote = envBlank, 0
	} else if !isSpace(c) {
		e.state = envError
	}
}

// text reads c, a byte of the name or the value.
func (e *envState) text(c byte, i int) int {
	if e.quote != 0 && c == e.quote {
		e.state++
		return i + 1
	}
	if e.state == envName {
		return e.nameByte(c, i)
	}
	e.value.WriteByte(c)
	return i + 1
}

// nameByte reads c, a byte of the name: a blank or an = ends a name with
// no quote, and an = in a quoted name makes the line no setting.
func (e *envState) nameByte(c byte, i int) int {
	switch {
	case e.quote != 0 && c == '=':
		e.state = envError
		return i
	case e.quote == 0 && isSpace(c):
		e.state++
		return i + 1
	case e.quote == 0 && c == '=':
		e.state++
		return i
	}
	e.name.WriteByte(c)
	return i + 1
}

func isSpace(c byte) bool { return strings.IndexByte(cSpace, c) >= 0 }
