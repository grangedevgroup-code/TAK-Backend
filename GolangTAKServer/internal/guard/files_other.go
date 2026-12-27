//go:build !unix

package guard

// openFileLimit is zero because only Unix systems limit open files.
func openFileLimit() uint64 { return 0 }
