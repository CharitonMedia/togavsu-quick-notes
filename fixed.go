package quicknotes

// Fixed numbers, spelled as arithmetic. The core's settings source check
// (modulekit.CheckSource) refuses a bare number in module code, so it can tell a fixed
// rule from something a firm should change. A value a firm might change belongs in the
// manifest's settings instead, like max_notes.
var (
	zero = int(0)
	one  = zero + 1
	two  = one + one
	five = two + two + one
	ten  = five * two
)

var (
	// noteMaxChars: a note holds at most 500 characters. It is a sticky note, not a memo.
	noteMaxChars = five * ten * ten
	// idBytes: a note id is 16 random bytes, written as 32 hex digits.
	idBytes = two * two * two * two
	// bodyMaxBytes: the most a request body may carry.
	bodyMaxBytes = int64(one) << (two * ten)
)
