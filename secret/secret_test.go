package secret

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// writeFile writes content to a new file in a test directory and returns its path.
func writeFile(t *testing.T, content []byte) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "secret")
	if err := os.WriteFile(path, content, 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestReadKey(t *testing.T) {
	key := bytes.Repeat([]byte{0x0a}, 32) // newline bytes must stay: keys are raw
	got, err := ReadKey(writeFile(t, key), 32)
	if err != nil || !bytes.Equal(got, key) {
		t.Fatalf("ReadKey = %x, %v", got, err)
	}
}

func TestReadKeyRejectsWrongSize(t *testing.T) {
	for _, n := range []int{0, 31, 33} {
		_, err := ReadKey(writeFile(t, make([]byte, n)), 32)
		if !errors.Is(err, ErrSize) {
			t.Errorf("%d bytes: err = %v, want ErrSize", n, err)
		}
	}
}

func TestReadKeyMissingFile(t *testing.T) {
	_, err := ReadKey(filepath.Join(t.TempDir(), "absent"), 32)
	if !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("err = %v, want os.ErrNotExist", err)
	}
}

func TestReadPassword(t *testing.T) {
	for _, content := range []string{"pa55word", "pa55word\n", "pa55word\n\n"} {
		got, err := ReadPassword(writeFile(t, []byte(content)))
		if err != nil || got != "pa55word" {
			t.Errorf("ReadPassword(%q) = %q, %v", content, got, err)
		}
	}
}

func TestReadPasswordKeepsInnerBytes(t *testing.T) {
	got, err := ReadPassword(writeFile(t, []byte(" a b\r\n")))
	if err != nil || got != " a b\r" {
		t.Fatalf("ReadPassword = %q, %v", got, err)
	}
}

func TestReadPasswordRejectsEmpty(t *testing.T) {
	for _, content := range []string{"", "\n", "\n\n"} {
		_, err := ReadPassword(writeFile(t, []byte(content)))
		if !errors.Is(err, ErrEmpty) {
			t.Errorf("ReadPassword(%q): err = %v, want ErrEmpty", content, err)
		}
	}
}

func TestErrorsHideContents(t *testing.T) {
	_, err := ReadKey(writeFile(t, []byte("not-a-key-but-secret")), 32)
	if err == nil || strings.Contains(err.Error(), "secret-") {
		t.Fatalf("err = %v", err)
	}
}
