//go:build !windows

package authstate

const maxStoredSize = maxSize

func protect(b []byte) ([]byte, error)   { return b, nil }
func unprotect(b []byte) ([]byte, error) { return b, nil }
