package profile

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/calghar/gas-cli/internal/config"
)

func TestUpsertPreservesExistingEmailsPATAndSSHKey(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)

	cfg := &config.Config{Profiles: map[string]*config.Profile{}}
	initial := &config.Profile{
		Name:         "work",
		PrimaryEmail: "work@example.com",
		Emails:       []string{"work@example.com", "alt@example.com"},
		PAT:          "ghp_keep",
		SSHKeyPath:   filepath.Join(home, ".ssh", "custom_key"),
	}
	if err := cfg.AddProfile(initial); err != nil {
		t.Fatal(err)
	}

	update := &config.Profile{
		Name:         "work",
		PrimaryEmail: "work@example.com",
		GitName:      "Updated Name",
	}
	if err := Upsert(cfg, update); err != nil {
		t.Fatalf("Upsert: %v", err)
	}

	got := cfg.Profiles["work"]
	if got.PAT != "ghp_keep" {
		t.Errorf("PAT = %q, want ghp_keep", got.PAT)
	}
	if got.SSHKeyPath != initial.SSHKeyPath {
		t.Errorf("SSHKeyPath = %q, want %q", got.SSHKeyPath, initial.SSHKeyPath)
	}
	if len(got.Emails) != 2 || got.Emails[0] != "work@example.com" || got.Emails[1] != "alt@example.com" {
		t.Errorf("Emails = %#v, want both existing emails preserved", got.Emails)
	}
	if got.GitName != "Updated Name" {
		t.Errorf("GitName = %q, want Updated Name", got.GitName)
	}
	if _, err := os.UserHomeDir(); err != nil {
		t.Fatal(err)
	}
}

func TestUpsertNewProfileGetsDefaultSSHKeyPath(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)

	cfg := &config.Config{Profiles: map[string]*config.Profile{}}
	p := &config.Profile{Name: "AI_worker", PrimaryEmail: "me@example.com"}
	if err := Upsert(cfg, p); err != nil {
		t.Fatalf("Upsert: %v", err)
	}
	want := filepath.Join(home, ".ssh", "id_AI_worker")
	if cfg.Profiles["AI_worker"].SSHKeyPath != want {
		t.Fatalf("SSHKeyPath = %q, want %q", cfg.Profiles["AI_worker"].SSHKeyPath, want)
	}
}
