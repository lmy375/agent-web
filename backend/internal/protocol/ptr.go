package protocol

// Ptr returns a pointer to v, for the optional wire fields whose absence has
// its own meaning.
func Ptr[T any](v T) *T { return &v }
