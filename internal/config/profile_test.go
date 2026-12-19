package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/calghar/gas-cli/internal/secrets"
)

func TestProfileValidateName(t *testing.T) {
	valid := []string{"work", "work_2", "MyProfile", "AI_worker", "123"}
	for _, name := range valid {
		p := &Profile{Name: name}
		if err := p.Validate(); err != nil {
			t.Errorf("name %q should be valid: %v", name, err)
		}
	}

	invalid := []string{"", "work-profile", "work.profile", "work/profile", "AI worker", "my profile", "..", " work", "work ", "work\nprofile"}
	for _, name := range invalid {
		p := &Profile{Name: name}
		if err := p.Validate(); err == nil {
			t.Errorf("name %q should be invalid", name)
		}
	}
}

func TestProfileValidateFields(t *testing.T) {
	if err := (&Profile{Name: "work", GPGKey: "abcdef12"}).Validate(); err != nil {
		t.Errorf("lowercase GPG key should be valid: %v", err)
	}
	if err := (&Profile{Name: "work", PAT: "ghp_abc def"}).Validate(); err == nil {
		t.Error("PAT with whitespace should be invalid")
	}
	if err := (&Profile{Name: "work", GitName: "bad\nname"}).Validate(); err == nil {
		t.Error("git name with newline should be invalid")
	}
}

func TestConfigSaveLoadPerProfileCredentials(t *testing.T) {
	t.Setenv("HOME", t.TempDir())

	mgr, err := NewConfigManager()
	if err != nil {
		t.Fatalf("NewConfigManager: %v", err)
	}
	cfg, err := mgr.Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	prof := &Profile{Name: "work", GitName: "alice", PrimaryEmail: "work@example.com", Emails: []string{"work@example.com"}, PAT: "ghp_secret"}
	if err := cfg.AddProfile(prof); err != nil {
		t.Fatalf("AddProfile: %v", err)
	}
	if err := mgr.Save(cfg); err != nil {
		t.Fatalf("Save: %v", err)
	}

	configData, err := os.ReadFile(filepath.Join(os.Getenv("HOME"), ".gascli", "config.json"))
	if err != nil {
		t.Fatalf("read config: %v", err)
	}
	if strings.Contains(string(configData), "ghp_secret") || strings.Contains(string(configData), `"pat"`) {
		t.Fatalf("config.json must not contain PAT: %s", configData)
	}

	credPath, err := secrets.CredentialFilePath("work")
	if err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(credPath)
	if err != nil {
		t.Fatalf("stat credentials file: %v", err)
	}
	if perm := info.Mode().Perm(); perm != 0600 {
		t.Fatalf("credentials permissions = %o, want 600", perm)
	}
	token, err := mgr.secrets.Get("work")
	if err != nil || token != "ghp_secret" {
		t.Fatalf("stored token = %q, %v; want ghp_secret", token, err)
	}
	credData, _ := os.ReadFile(credPath)
	if !strings.Contains(string(credData), "https://alice:ghp_secret@github.com") {
		t.Fatalf("credentials file content = %q, want username alice", string(credData))
	}

	// Updating GitName and PAT must update the credentials file too.
	loaded, err := mgr.Load()
	if err != nil {
		t.Fatalf("reload: %v", err)
	}
	reloaded := loaded.Profiles["work"]
	if reloaded == nil || reloaded.PAT != "ghp_secret" {
		t.Fatalf("reloaded PAT = %#v", reloaded)
	}
	reloaded.GitName = "alice updated"
	reloaded.PAT = "ghp_rotated"
	if err := mgr.Save(loaded); err != nil {
		t.Fatalf("Save updated: %v", err)
	}
	credData, _ = os.ReadFile(credPath)
	if !strings.Contains(string(credData), "https://alice-updated:ghp_rotated@github.com") {
		t.Fatalf("credentials file not updated: %q", string(credData))
	}

	reloaded.PAT = ""
	if err := mgr.Save(loaded); err != nil {
		t.Fatalf("Save clear: %v", err)
	}
	if _, err := os.Stat(credPath); !os.IsNotExist(err) {
		t.Fatalf("credentials file should be deleted after clearing PAT, stat err=%v", err)
	}
}

func TestConfigLoadMigratesLegacyPAT(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	dir := filepath.Join(home, ".gascli")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	legacy := map[string]any{
		"profiles": map[string]any{
			"work": map[string]any{
				"name":          "work",
				"primary_email": "work@example.com",
				"emails":        []string{"work@example.com"},
				"pat":           "ghp_legacy",
			},
			"personal": map[string]any{"name": "personal"},
		},
		"directory_rules": []any{},
		"current_profile": "work",
	}
	data, _ := json.Marshal(legacy)
	if err := os.WriteFile(filepath.Join(dir, "config.json"), data, 0600); err != nil {
		t.Fatal(err)
	}
	legacyCred := filepath.Join(dir, "credentials-personal")
	if err := os.WriteFile(legacyCred, []byte("https://git:ghp_oldfile@github.com\n"), 0600); err != nil {
		t.Fatal(err)
	}

	mgr, err := NewConfigManager()
	if err != nil {
		t.Fatalf("NewConfigManager: %v", err)
	}
	cfg, err := mgr.Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Profiles["work"] == nil || cfg.Profiles["work"].PAT != "ghp_legacy" {
		t.Fatalf("work PAT not migrated: %#v", cfg.Profiles["work"])
	}
	if cfg.Profiles["personal"] == nil || cfg.Profiles["personal"].PAT != "ghp_oldfile" {
		t.Fatalf("personal PAT not migrated: %#v", cfg.Profiles["personal"])
	}

	workToken, err := mgr.secrets.Get("work")
	if err != nil || workToken != "ghp_legacy" {
		t.Fatalf("work per-profile credential = %q, %v", workToken, err)
	}
	personalToken, err := mgr.secrets.Get("personal")
	if err != nil || personalToken != "ghp_oldfile" {
		t.Fatalf("personal per-profile credential = %q, %v", personalToken, err)
	}

	rewritten, _ := os.ReadFile(filepath.Join(dir, "config.json"))
	if strings.Contains(string(rewritten), "ghp_legacy") || strings.Contains(string(rewritten), `"pat"`) {
		t.Fatalf("legacy PAT still in config.json: %s", rewritten)
	}
}

func TestConfigLoadMigratesCentralJSONStore(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	dir := filepath.Join(home, ".gascli")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	config := map[string]any{
		"profiles": map[string]any{
			"work": map[string]any{"name": "work"},
		},
		"directory_rules": []any{},
	}
	data, _ := json.Marshal(config)
	if err := os.WriteFile(filepath.Join(dir, "config.json"), data, 0600); err != nil {
		t.Fatal(err)
	}
	central := map[string]any{"version": 1, "tokens": map[string]string{"work": "ghp_central"}}
	data, _ = json.Marshal(central)
	if err := os.WriteFile(filepath.Join(dir, "credentials.json"), data, 0600); err != nil {
		t.Fatal(err)
	}

	mgr, err := NewConfigManager()
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := mgr.Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Profiles["work"].PAT != "ghp_central" {
		t.Fatalf("work PAT = %q", cfg.Profiles["work"].PAT)
	}
	token, _ := mgr.secrets.Get("work")
	if token != "ghp_central" {
		t.Fatalf("per-profile token = %q", token)
	}
	if _, err := os.Stat(filepath.Join(dir, "credentials.json")); !os.IsNotExist(err) {
		t.Fatalf("legacy central JSON store should be removed, stat err=%v", err)
	}
}

func TestGetProfileForDirectoryBoundary(t *testing.T) {
	cfg := &Config{
		Profiles: map[string]*Profile{
			"work": {Name: "work"},
		},
		DirectoryRules: []DirectoryRule{
			{Path: "/home/user", Profile: "work"},
		},
	}
	if got, err := cfg.GetProfileForDirectory("/home/user/project"); err != nil || got != "work" {
		t.Fatalf("child dir = %q, %v; want work", got, err)
	}
	if _, err := cfg.GetProfileForDirectory("/home/user2/project"); err == nil {
		t.Fatal("sibling path /home/user2 must not match /home/user")
	}
}
