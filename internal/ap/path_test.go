package ap

import (
	"os"
	"path/filepath"
	"testing"
)

func TestDefaultDatabasePathIsNextToExecutable(t *testing.T) {
	path, err := defaultDatabasePath()
	if err != nil {
		t.Fatalf("defaultDatabasePath() error = %v", err)
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	if resolved, err := filepath.EvalSymlinks(exe); err == nil {
		exe = resolved
	}
	exe, err = filepath.Abs(exe)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := filepath.Dir(path), filepath.Dir(exe); got != want {
		t.Fatalf("database directory = %q, want %q", got, want)
	}
	if got, want := filepath.Base(path), "apiarypost.db"; got != want {
		t.Fatalf("database name = %q, want %q", got, want)
	}
}
