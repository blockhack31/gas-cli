package ssh

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/calghar/gas-cli/internal/config"
)

func TestGetHostAliasReplacesSpaces(t *testing.T) {
	if got := GetHostAlias("my work profile"); got != "github.com-my-work-profile" {
		t.Fatalf("GetHostAlias = %q", got)
	}
	if got := GetHostAlias("AI_worker"); got != "github.com-AI_worker" {
		t.Fatalf("GetHostAlias = %q", got)
	}
}

func TestEnsureAndRemoveProfileEntryExactMatch(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)

	mgr, err := NewConfigManager()
	if err != nil {
		t.Fatalf("NewConfigManager: %v", err)
	}
	work := &config.Profile{Name: "work"}
	works := &config.Profile{Name: "works"}
	if err := mgr.EnsureProfileEntry(work); err != nil {
		t.Fatalf("EnsureProfileEntry work: %v", err)
	}
	if err := mgr.EnsureProfileEntry(works); err != nil {
		t.Fatalf("EnsureProfileEntry works: %v", err)
	}
	// Adding "work" again must not be considered already present by matching "works".
	if !mgr.entryExists(GetHostAlias("work")) {
		t.Fatal("expected work entry to exist")
	}
	if err := mgr.RemoveProfileEntry("work"); err != nil {
		t.Fatalf("RemoveProfileEntry work: %v", err)
	}

	data, err := os.ReadFile(filepath.Join(home, ".ssh", "config"))
	if err != nil {
		t.Fatal(err)
	}
	content := string(data)
	if strings.Contains(content, "Host github.com-work\n") {
		t.Fatalf("work entry was not removed:\n%s", content)
	}
	if !strings.Contains(content, "Host github.com-works") {
		t.Fatalf("works entry was incorrectly removed:\n%s", content)
	}
	if !strings.Contains(content, "# GitHub profile: works") {
		t.Fatalf("works comment was incorrectly removed:\n%s", content)
	}
}
