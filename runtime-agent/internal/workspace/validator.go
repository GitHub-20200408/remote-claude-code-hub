package workspace

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

const (
	CodeNotFound     = "WORKSPACE_NOT_FOUND"
	CodeAccessDenied = "WORKSPACE_ACCESS_DENIED"
)

type ValidationError struct {
	Code    string
	Message string
}

func (e *ValidationError) Error() string { return e.Message }

type Validator struct {
	roots []string
}

func NewValidator(allowedDirectories []string) (*Validator, error) {
	roots := make([]string, 0, len(allowedDirectories))
	seen := make(map[string]struct{}, len(allowedDirectories))
	for _, directory := range allowedDirectories {
		canonical, err := canonicalDirectory(directory)
		if err != nil {
			return nil, fmt.Errorf("workspace allowed directory %q: %w", directory, err)
		}
		if _, exists := seen[canonical]; exists {
			continue
		}
		seen[canonical] = struct{}{}
		roots = append(roots, canonical)
	}
	return &Validator{roots: roots}, nil
}

func (v *Validator) AllowedDirectories() []string {
	return append([]string{}, v.roots...)
}

func (v *Validator) Validate(path string) (string, error) {
	if len(v.roots) == 0 {
		return "", &ValidationError{Code: CodeAccessDenied, Message: "no workspace directories are allowed"}
	}
	canonical, err := canonicalDirectory(path)
	if err != nil {
		return "", err
	}
	for _, root := range v.roots {
		if withinDirectory(root, canonical) {
			if err := checkPermissions(canonical); err != nil {
				return "", &ValidationError{Code: CodeAccessDenied, Message: fmt.Sprintf("workspace directory is not readable, writable, and searchable: %v", err)}
			}
			return canonical, nil
		}
	}
	return "", &ValidationError{Code: CodeAccessDenied, Message: "workspace directory is outside the allowed directories"}
}

func canonicalDirectory(path string) (string, error) {
	if path == "" || !filepath.IsAbs(path) {
		return "", &ValidationError{Code: CodeAccessDenied, Message: "workspace directory must be an absolute path"}
	}
	canonical, err := filepath.EvalSymlinks(filepath.Clean(path))
	if err != nil {
		if os.IsNotExist(err) {
			return "", &ValidationError{Code: CodeNotFound, Message: "workspace directory does not exist"}
		}
		return "", &ValidationError{Code: CodeAccessDenied, Message: fmt.Sprintf("workspace directory cannot be resolved: %v", err)}
	}
	info, err := os.Stat(canonical)
	if err != nil {
		if os.IsNotExist(err) {
			return "", &ValidationError{Code: CodeNotFound, Message: "workspace directory does not exist"}
		}
		return "", &ValidationError{Code: CodeAccessDenied, Message: fmt.Sprintf("workspace directory cannot be accessed: %v", err)}
	}
	if !info.IsDir() {
		return "", &ValidationError{Code: CodeAccessDenied, Message: "workspace path is not a directory"}
	}
	if sensitiveDirectory(canonical) {
		return "", &ValidationError{Code: CodeAccessDenied, Message: "workspace directory is a sensitive system directory"}
	}
	return canonical, nil
}

func withinDirectory(root, path string) bool {
	relative, err := filepath.Rel(root, path)
	if err != nil || filepath.IsAbs(relative) {
		return false
	}
	return relative == "." || (relative != ".." && !strings.HasPrefix(relative, ".."+string(filepath.Separator)))
}

func sensitiveDirectory(path string) bool {
	for _, sensitive := range []string{"/", "/boot", "/dev", "/etc", "/proc", "/run", "/sys"} {
		if sensitive == "/" {
			if path == "/" {
				return true
			}
			continue
		}
		if withinDirectory(sensitive, path) {
			return true
		}
	}
	return false
}

func checkPermissions(path string) error {
	if _, err := os.ReadDir(path); err != nil {
		return err
	}
	file, err := os.CreateTemp(path, ".rcch-workspace-check-*")
	if err != nil {
		return err
	}
	name := file.Name()
	if err := file.Close(); err != nil {
		_ = os.Remove(name)
		return err
	}
	return os.Remove(name)
}
