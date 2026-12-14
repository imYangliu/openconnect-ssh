package authstate

import (
	"bytes"
	"errors"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Encrypt the entire envelope including the gateway and user identity. No
// machine-wide flag: restores must run as the original interactive user.
const magic = "TUNLESS-DPAPI\x01"
const maxStoredSize = maxSize + (64 << 10)

func protect(plain []byte) ([]byte, error) {
	in := windows.DataBlob{Size: uint32(len(plain)), Data: unsafe.SliceData(plain)}
	var out windows.DataBlob
	if err := windows.CryptProtectData(&in, nil, nil, 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN, &out); err != nil {
		return nil, errors.New("Windows DPAPI could not protect authentication state")
	}
	defer windows.LocalFree(windows.Handle(unsafe.Pointer(out.Data)))
	if out.Size == 0 || out.Size > uint32(maxStoredSize-len(magic)) {
		return nil, errors.New("invalid protected authentication state size")
	}
	return append([]byte(magic), unsafe.Slice(out.Data, out.Size)...), nil
}

func unprotect(stored []byte) ([]byte, error) {
	if !bytes.HasPrefix(stored, []byte(magic)) || len(stored) == len(magic) {
		return nil, errDecrypt
	}
	b := stored[len(magic):]
	in := windows.DataBlob{Size: uint32(len(b)), Data: unsafe.SliceData(b)}
	var out windows.DataBlob
	if err := windows.CryptUnprotectData(&in, nil, nil, 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN, &out); err != nil {
		return nil, errDecrypt
	}
	defer windows.LocalFree(windows.Handle(unsafe.Pointer(out.Data)))
	if out.Size == 0 || out.Size > maxSize {
		return nil, errDecrypt
	}
	raw := unsafe.Slice(out.Data, out.Size)
	defer clear(raw)
	return bytes.Clone(raw), nil
}
