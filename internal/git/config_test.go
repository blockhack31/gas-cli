package git

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/calghar/gas-cli/internal/config"
	"github.com/calghar/gas-cli/internal/secrets"
)

func TestSetupProfileUsesStoreFileAndUsername(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)

	legacyDir := filepath.Join(home, ".gascli")
	if err := os.MkdirAll(legacyDir, 0700); err != nil {
		t.Fatal(err)
	}
	legacyCred := filepath.Join(legacyDir, "credentials-my_profile")
	if err := os.WriteFile(legacyCred, []byte("https://git:ghp_legacy@github.com\n"), 0600); err != nil {
		t.Fatal(err)
	}
	legacyProfileConfig := filepath.Join(home, ".gitconfig-my_profile")
	if err := os.WriteFile(legacyProfileConfig, []byte("[user]\n\tname = old\n"), 0600); err != nil {
		t.Fatal(err)
	}

	gm, err := NewConfigManager()
	if err != nil {
		t.Fatal(err)
	}
	prof := &config.Profile{
		Name:         "my_profile",
		PrimaryEmail: "me@example.com",
		GitName:      "My Name",
		GPGKey:       "ABCD1234",
		PAT:          "ghp_secret_should_not_be_written",
	}
	if err := gm.SetupProfile(prof, ""); err != nil {
		t.Fatalf("SetupProfile: %v", err)
	}

	profileConfigPath, err := secrets.ProfileConfigPath("my_profile")
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(profileConfigPath)
	if err != nil {
		t.Fatalf("read profile config: %v", err)
	}
	content := string(data)
	if strings.Contains(content, prof.PAT) {
		t.Fatal("profile gitconfig must not contain the PAT")
	}
	if !strings.Contains(content, "store --file") || !strings.Contains(content, "credential \"https://github.com\"") {
		t.Fatalf("profile gitconfig missing git-credential-store helper:\n%s", content)
	}
	if !strings.Contains(content, "username = \"My-Name\"") {
		t.Fatalf("profile gitconfig missing credential username derived from GitName:\n%s", content)
	}
	credPath, err := secrets.CredentialFilePath("my_profile")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(content, credPath) {
		t.Fatalf("profile gitconfig missing credentials file path %q:\n%s", credPath, content)
	}
	if strings.Contains(content, "sshCommand") {
		t.Fatalf("profile gitconfig should not set core.sshCommand:\n%s", content)
	}
	if !strings.Contains(content, "[user]") || !strings.Contains(content, "signingkey") {
		t.Fatalf("profile gitconfig missing user/signing key section:\n%s", content)
	}
	if _, err := os.Stat(legacyCred); !os.IsNotExist(err) {
		t.Fatalf("legacy credentials file should be removed, stat err = %v", err)
	}
	if _, err := os.Stat(legacyProfileConfig); !os.IsNotExist(err) {
		t.Fatalf("legacy profile config should be removed, stat err = %v", err)
	}
	info, err := os.Stat(profileConfigPath)
	if err != nil {
		t.Fatal(err)
	}
	if perm := info.Mode().Perm(); perm != 0600 {
		t.Fatalf("profile config permissions = %o, want 600", perm)
	}
}

func TestCredentialStoreHelperQuoting(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	helper, err := credentialStoreHelper("my_profile")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(helper, "store --file '") {
		t.Fatalf("helper = %q, want quoted store --file", helper)
	}
}

func TestIncludeIfKey(t *testing.T) {
	key, err := includeIfKey("/tmp/work/project")
	if err != nil {
		t.Fatal(err)
	}
	if key != "includeIf.gitdir:/tmp/work/project/.path" {
		t.Fatalf("includeIfKey = %q", key)
	}
}
