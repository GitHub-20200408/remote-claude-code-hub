package workspace

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestValidatorCanonicalizesAndChecksWorkspace(t *testing.T) {
	root := filepath.Join(t.TempDir(), "projects")
	if err := os.MkdirAll(filepath.Join(root, "demo"), 0o700); err != nil {
		t.Fatal(err)
	}
	validator, err := NewValidator([]string{root})
	if err != nil {
		t.Fatal(err)
	}
	canonical, err := validator.Validate(filepath.Join(root, "demo", "..", "demo"))
	if err != nil || canonical != filepath.Join(root, "demo") {
		t.Fatalf("Validate() = %q, %v", canonical, err)
	}
	link := filepath.Join(filepath.Dir(root), "demo-link")
	if err := os.Symlink(filepath.Join(root, "demo"), link); err != nil {
		t.Skipf("symlinks are unavailable: %v", err)
	}
	canonical, err = validator.Validate(link)
	if err != nil || canonical != filepath.Join(root, "demo") {
		t.Fatalf("Validate(link) = %q, %v", canonical, err)
	}
}

func TestValidatorRejectsUnauthorizedPaths(t *testing.T) {
	base := t.TempDir()
	root := filepath.Join(base, "projects")
	outside := filepath.Join(base, "projects-escape")
	if err := os.MkdirAll(root, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(outside, 0o700); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(root, "file")
	if err := os.WriteFile(file, []byte("not a directory"), 0o600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(root, "escape")
	if err := os.Symlink(outside, link); err != nil {
		t.Skipf("symlinks are unavailable: %v", err)
	}
	validator, err := NewValidator([]string{root})
	if err != nil {
		t.Fatal(err)
	}
	for name, test := range map[string]struct {
		path string
		code string
	}{
		"relative":       {path: "projects/demo", code: CodeAccessDenied},
		"missing":        {path: filepath.Join(root, "missing"), code: CodeNotFound},
		"file":           {path: file, code: CodeAccessDenied},
		"outside":        {path: outside, code: CodeAccessDenied},
		"symlink escape": {path: link, code: CodeAccessDenied},
		"sensitive":      {path: "/etc", code: CodeAccessDenied},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := validator.Validate(test.path)
			var validationErr *ValidationError
			if !errors.As(err, &validationErr) || validationErr.Code != test.code {
				t.Fatalf("Validate(%q) error = %v, want %s", test.path, err, test.code)
			}
		})
	}
}

func TestValidatorFailsClosedWithoutAllowedDirectories(t *testing.T) {
	validator, err := NewValidator(nil)
	if err != nil {
		t.Fatal(err)
	}
	if paths := validator.AllowedDirectories(); paths == nil || len(paths) != 0 {
		t.Fatalf("AllowedDirectories() = %#v, want non-nil empty slice", paths)
	}
	_, err = validator.Validate(t.TempDir())
	var validationErr *ValidationError
	if !errors.As(err, &validationErr) || validationErr.Code != CodeAccessDenied {
		t.Fatalf("Validate() error = %v, want access denied", err)
	}
}

func TestValidatorChecksPermissions(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("permission bits are not reliable on this platform or user")
	}
	root := t.TempDir()
	validator, err := NewValidator([]string{root})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(root, 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(root, 0o700) })
	if _, err := validator.Validate(root); err == nil {
		t.Fatal("Validate() unexpectedly accepted an inaccessible directory")
	}
}

func TestNewValidatorRejectsInvalidRoot(t *testing.T) {
	if _, err := NewValidator([]string{"relative/path"}); err == nil {
		t.Fatal("NewValidator() accepted a relative root")
	}
}
