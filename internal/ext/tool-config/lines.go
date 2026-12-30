package toolconfig

import "github.com/f-klement/errata/internal/extract/core/lineend"

// lineStarts is lineend.Starts: errata's one rule for where a line ends.
func lineStarts(data []byte) []int { return lineend.Starts(data) }
