package bootstrapadmin

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestNewPasswordIsRandomURLSafeAndMeetsMinimumLength(t *testing.T) {
	first, err := newPassword()
	if err != nil {
		t.Fatalf("newPassword() error = %v", err)
	}
	second, err := newPassword()
	if err != nil {
		t.Fatalf("newPassword() second call error = %v", err)
	}

	if len(first) < 12 {
		t.Fatalf("generated password length = %d, want at least 12", len(first))
	}
	if first == second {
		t.Fatal("two generated passwords should not be equal")
	}
	if strings.ContainsAny(first, "+/= \r\n\t ") {
		t.Fatal("generated password contains characters awkward to copy")
	}
}

func TestPrepareInitialPasswordFileIsPrivateReusableAndOneTime(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX file permission assertions require Linux; run this test in WSL or Linux")
	}
	dir := t.TempDir()
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatalf("restrict test secret directory: %v", err)
	}
	path := filepath.Join(dir, "initial-password")

	first, created, err := prepareInitialPasswordFile(path)
	if err != nil {
		t.Fatalf("prepareInitialPasswordFile() error = %v", err)
	}
	if !created {
		t.Fatal("first call must create the password file")
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat password file: %v", err)
	}
	if got := info.Mode().Perm(); got != 0o600 {
		t.Fatalf("password file mode = %04o, want 0600", got)
	}

	second, created, err := prepareInitialPasswordFile(path)
	if err != nil {
		t.Fatalf("reuse password file: %v", err)
	}
	if created {
		t.Fatal("existing password file must not be overwritten")
	}
	if second != first {
		t.Fatal("restart did not reuse the pending initial password")
	}

	var output strings.Builder
	if err := ConsumeInitialPasswordFile(path, &output); err != nil {
		t.Fatalf("ConsumeInitialPasswordFile() error = %v", err)
	}
	if output.String() != first+"\n" {
		t.Fatal("one-time delivery returned an unexpected value")
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("password file still exists after delivery, stat error = %v", err)
	}
	if err := ConsumeInitialPasswordFile(path, &output); err == nil {
		t.Fatal("second one-time delivery must fail after the file is removed")
	}
}

func TestPrepareInitialPasswordFileRejectsMissingOrInsecureLocation(t *testing.T) {
	if _, _, err := prepareInitialPasswordFile(""); err == nil {
		t.Fatal("empty password output path must be rejected")
	}
	if _, _, err := prepareInitialPasswordFile("relative/password"); err == nil {
		t.Fatal("relative password output path must be rejected")
	}

	if runtime.GOOS == "windows" {
		t.Skip("POSIX directory permission validation requires Linux; run this test in WSL or Linux")
	}

	dir := t.TempDir()
	if err := os.Chmod(dir, 0o755); err != nil {
		t.Fatalf("make test directory intentionally insecure: %v", err)
	}
	if _, _, err := prepareInitialPasswordFile(filepath.Join(dir, "initial-password")); err == nil {
		t.Fatal("group/world accessible password directory must be rejected")
	}
}

func TestValidateEmail(t *testing.T) {
	for _, email := range []string{
		"admin@localhost.test",
		"owner@example.com",
	} {
		if err := validateEmail(email); err != nil {
			t.Errorf("validateEmail(%q) error = %v", email, err)
		}
	}

	for _, email := range []string{
		"",
		"not-an-email",
		"Admin User <admin@example.com>",
		"admin@example.com\r\nBcc: attacker@example.com",
	} {
		if err := validateEmail(email); err == nil {
			t.Errorf("validateEmail(%q) expected an error", email)
		}
	}
}
