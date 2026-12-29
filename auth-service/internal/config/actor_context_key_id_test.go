package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestReadActorContextKeyIDAcceptsProtectedHexID(t *testing.T) {
	path := filepath.Join(t.TempDir(), "actor-key-id")
	if err := os.WriteFile(path, []byte("0123456789abcdef"), 0600); err != nil {
		t.Fatal(err)
	}
	got, err := readActorContextKeyID(path)
	if err != nil {
		t.Fatal(err)
	}
	if got != "0123456789abcdef" {
		t.Fatalf("key ID = %q", got)
	}
}

func TestReadActorContextKeyIDRejectsInvalidContentAndPermissions(t *testing.T) {
	cases := []struct {
		name string
		value string
		mode os.FileMode
	}{
		{name: "short", value: "0123", mode: 0600},
		{name: "uppercase", value: "0123456789ABCDEF", mode: 0600},
		{name: "non-hex", value: "0123456789abcdeg", mode: 0600},
		{name: "world-readable", value: "0123456789abcdef", mode: 0644},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "actor-key-id")
			if err := os.WriteFile(path, []byte(test.value), test.mode); err != nil {
				t.Fatal(err)
			}
			if _, err := readActorContextKeyID(path); err == nil {
				t.Fatal("invalid actor key ID file was accepted")
			}
		})
	}
}

func TestReadActorContextKeyIDRejectsSymlink(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "target")
	link := filepath.Join(dir, "link")
	if err := os.WriteFile(target, []byte("0123456789abcdef"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, link); err != nil {
		t.Skipf("symlinks are unavailable: %v", err)
	}
	if _, err := readActorContextKeyID(link); err == nil {
		t.Fatal("actor key ID symlink was accepted")
	}
}
