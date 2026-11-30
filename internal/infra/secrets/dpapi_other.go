//go:build !windows

package secrets

import "errors"

var errDPAPIUnsupported = errors.New("DPAPI is only supported on Windows")

func protectDPAPI(_ []byte) ([]byte, error) {
	return nil, errDPAPIUnsupported
}

func unprotectDPAPI(_ []byte) ([]byte, error) {
	return nil, errDPAPIUnsupported
}
