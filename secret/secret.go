// Package secret reads Docker secret files: raw keys of an exact size, such as
// k_S and k_M, and database passwords. Errors never contain a file's contents.
package secret

import (
	"errors"
	"fmt"
	"os"
	"strings"
)

var (
	// ErrSize means a key file does not hold exactly the expected number of bytes.
	ErrSize = errors.New("secret: key file has the wrong size")
	// ErrEmpty means a password file holds no password.
	ErrEmpty = errors.New("secret: password file is empty")
)

// ReadKey reads the raw key in the file at path and checks that it is exactly
// size bytes long. A key file written by `head -c 32 /dev/urandom` has no
// newline, so no byte is trimmed: a wrong size means a wrong file.
func ReadKey(path string, size int) ([]byte, error) {
	b, err := os.ReadFile(path) //nolint:gosec // the path comes from the service's own configuration
	if err != nil {
		return nil, fmt.Errorf("secret: read key file: %w", err)
	}
	if len(b) != size {
		clear(b)
		return nil, ErrSize
	}
	return b, nil
}

// ReadPassword reads the password in the file at path. Trailing newlines are
// removed, as the shell does when anon-fb's init script reads the same file
// to set the role's password, so both sides agree on the password.
func ReadPassword(path string) (string, error) {
	b, err := os.ReadFile(path) //nolint:gosec // the path comes from the service's own configuration
	if err != nil {
		return "", fmt.Errorf("secret: read password file: %w", err)
	}
	pw := strings.TrimRight(string(b), "\n")
	clear(b)
	if pw == "" {
		return "", ErrEmpty
	}
	return pw, nil
}
