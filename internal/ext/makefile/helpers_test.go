package makefile

import "regexp"

// anyLine is a recipe pattern every line matches.
var anyLine = regexp.MustCompile(".*")
