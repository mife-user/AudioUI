//go:build windows

package secrets

import (
	"fmt"
	"unsafe"

	"golang.org/x/sys/windows"
)

var dpapiEntropy = []byte("audio-ui:secrets:v1")

func protectDPAPI(plain []byte) ([]byte, error) {
	inBlob := bytesToDataBlob(plain)
	entropy := bytesToDataBlob(dpapiEntropy)
	var outBlob windows.DataBlob
	if err := windows.CryptProtectData(&inBlob, nil, &entropy, 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN, &outBlob); err != nil {
		return nil, fmt.Errorf("dpapi protect: %w", err)
	}
	if outBlob.Data == nil {
		return nil, fmt.Errorf("dpapi protect: empty output")
	}
	defer func() {
		_, _ = windows.LocalFree(windows.Handle(unsafe.Pointer(outBlob.Data)))
	}()
	cipher := make([]byte, outBlob.Size)
	copy(cipher, unsafe.Slice(outBlob.Data, outBlob.Size))
	return cipher, nil
}

func unprotectDPAPI(cipher []byte) ([]byte, error) {
	inBlob := bytesToDataBlob(cipher)
	entropy := bytesToDataBlob(dpapiEntropy)
	var outBlob windows.DataBlob
	if err := windows.CryptUnprotectData(&inBlob, nil, &entropy, 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN, &outBlob); err != nil {
		return nil, fmt.Errorf("dpapi unprotect: %w", err)
	}
	if outBlob.Data == nil {
		return []byte{}, nil
	}
	defer func() {
		_, _ = windows.LocalFree(windows.Handle(unsafe.Pointer(outBlob.Data)))
	}()
	plain := make([]byte, outBlob.Size)
	copy(plain, unsafe.Slice(outBlob.Data, outBlob.Size))
	return plain, nil
}

func bytesToDataBlob(data []byte) windows.DataBlob {
	if len(data) == 0 {
		return windows.DataBlob{}
	}
	return windows.DataBlob{
		Size: uint32(len(data)),
		Data: &data[0],
	}
}
