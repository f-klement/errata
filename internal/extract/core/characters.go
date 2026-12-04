package core

// NotUTF8 and LoneHalf are the refusals of a JSON string's byte or escape
// that readers read differently: encoding/json reads U+FFFD for each, while
// Python and Node refuse the byte and keep the half. They have one home so
// that the json, jsonc and json5 readers, and the fuzz oracles that allow
// them, word them the same.
const (
	NotUTF8  = "a byte that is not UTF-8, which JSON text is (RFC 8259, section 8.1); readers refuse it or read U+FFFD"
	LoneHalf = "a \\u escape of half a surrogate pair, with no other half: it is no character, and readers differ on what it reads as"
)
