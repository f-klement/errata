package audit

// filevercmp compares the file names a and b as gnulib's filevercmp does,
// which sort -V and ls -v order names by: a name's suffix, the longest
// run of a . and a letter or ~ then letters, digits and ~ at its end, is
// set aside first; the rest compare as Debian versions compare, runs of
// digits by value and other bytes with ~ first, then the end, then
// letters, then every other byte; when the rests are equal, the whole
// names compare the same way. A name that starts with . comes first.
func filevercmp(a, b string) int {
	if c, ok := leading(a, b); ok {
		return c
	}
	ap, bp := prefixLen(a), prefixLen(b)
	if c := verrevcmp(a[:ap], b[:bp]); c != 0 || (ap == len(a) && bp == len(b)) {
		return c
	}
	return verrevcmp(a, b)
}

// leading orders a and b where filevercmp decides before it compares
// versions: equal names, an empty name first, and a name that starts with
// a . before one that does not.
func leading(a, b string) (int, bool) {
	switch {
	case a == b:
		return 0, true
	case a == "" || b == "":
		return len(a) - len(b), true
	case (a[0] == '.') != (b[0] == '.'):
		if a[0] == '.' {
			return -1, true
		}
		return 1, true
	}
	return 0, false
}

// prefixLen is the length of s without its suffix, as file_prefixlen
// reads it: never all of s.
func prefixLen(s string) int {
	prefix := 0
	for i := 0; i < len(s); {
		i++
		prefix = i
		for i+1 < len(s) && s[i] == '.' && suffixByte(s[i+1], false) {
			i += 2
			for i < len(s) && suffixByte(s[i], true) {
				i++
			}
		}
	}
	return prefix
}

// suffixByte reports a byte a suffix may hold: a letter or ~, and with
// digits a digit too.
func suffixByte(c byte, digits bool) bool {
	return isAlpha(c) || c == '~' || (digits && isDigit(c))
}

// isAlpha reports an ASCII letter.
func isAlpha(c byte) bool { return c|0x20 >= 'a' && c|0x20 <= 'z' }

// order is the rank of s's byte at pos among the bytes that are no digit:
// ~ first, then the end, then a digit's place, letters, and every other
// byte.
func order(s string, pos int) int {
	switch {
	case pos == len(s):
		return -1
	case isDigit(s[pos]):
		return 0
	case isAlpha(s[pos]):
		return int(s[pos])
	case s[pos] == '~':
		return -2
	}
	return int(s[pos]) + 256
}

// verrevcmp compares a and b as dpkg's verrevcmp does.
func verrevcmp(a, b string) int {
	i, j := 0, 0
	for i < len(a) || j < len(b) {
		for (i < len(a) && !isDigit(a[i])) || (j < len(b) && !isDigit(b[j])) {
			if c := order(a, i) - order(b, j); c != 0 {
				return c
			}
			i, j = i+1, j+1
		}
		var c int
		if i, j, c = numbers(a, i, b, j); c != 0 {
			return c
		}
	}
	return 0
}

// numbers compares the runs of digits at a[i:] and b[j:] by value, and
// returns where each ends.
func numbers(a string, i int, b string, j int) (int, int, int) {
	i, j = pastZeros(a, i), pastZeros(b, j)
	first := 0
	for digitAt(a, i) && digitAt(b, j) {
		if first == 0 {
			first = int(a[i]) - int(b[j])
		}
		i, j = i+1, j+1
	}
	switch {
	case digitAt(a, i):
		return i, j, 1
	case digitAt(b, j):
		return i, j, -1
	}
	return i, j, first
}

// pastZeros is the index past the 0s at s[i:].
func pastZeros(s string, i int) int {
	for i < len(s) && s[i] == '0' {
		i++
	}
	return i
}

// digitAt reports a digit at s[i].
func digitAt(s string, i int) bool { return i < len(s) && isDigit(s[i]) }
