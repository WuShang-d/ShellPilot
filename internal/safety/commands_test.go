package safety

import (
	"reflect"
	"testing"
)

func TestCommandDropsCommonCredentialShapes(t *testing.T) {
	unsafe := []string{
		"export OPENAI_API_KEY=sk-secret",
		"curl -H 'Authorization: Bearer abc' example.com",
		"tool --password hunter2",
		"gh auth login --with-token ghp_abc",
		"echo -----BEGIN PRIVATE KEY-----",
	}
	for _, command := range unsafe {
		if got, ok := Command(command); ok || got != "" {
			t.Errorf("Command(%q) = %q, %v; want dropped", command, got, ok)
		}
	}
}

func TestCommandsPreservesSafeOrder(t *testing.T) {
	in := []string{"git status", "export API_TOKEN=secret", "go test ./..."}
	want := []string{"git status", "go test ./..."}
	if got := Commands(in); !reflect.DeepEqual(got, want) {
		t.Fatalf("Commands() = %v, want %v", got, want)
	}
}
