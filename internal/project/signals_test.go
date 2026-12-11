package project

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestSignalsAreBoundedAndStable(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"package.json", "go.mod", ".git"} {
		path := filepath.Join(dir, name)
		if name == ".git" {
			if err := os.Mkdir(path, 0o700); err != nil {
				t.Fatal(err)
			}
		} else if err := os.WriteFile(path, nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}

	want := []string{".git", "go.mod", "package.json"}
	if got := Signals(dir); !reflect.DeepEqual(got, want) {
		t.Fatalf("Signals() = %v, want %v", got, want)
	}
}

func TestSignalsMissingDirectoryIsEmpty(t *testing.T) {
	if got := Signals(filepath.Join(t.TempDir(), "missing")); len(got) != 0 {
		t.Fatalf("got %v", got)
	}
}
