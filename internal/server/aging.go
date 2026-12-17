package server

// A version remains safe for conditional reads only until the next expiry.
// This index holds one small entry per namespace, never per viewer.
type ageWindow struct {
	base, version string
	next          int64
	private       bool
}

func (w ageWindow) valid(base string, now int64) bool {
	return w.base == base && (w.next == 0 || now < w.next)
}
