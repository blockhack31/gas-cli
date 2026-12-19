package doctor

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/calghar/gas-cli/internal/config"
	"github.com/calghar/gas-cli/internal/git"
	"github.com/calghar/gas-cli/internal/secrets"
)

func setupValidHome(t *testing.T) (string, string) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)

	configMgr, err := config.NewConfigManager()
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := configMgr.Load()
	if err != nil {
		t.Fatal(err)
	}
	prof := &config.Profile{
		Name:         "work",
		GitName:      "alice",
		PrimaryEmail: "alice@example.com",
		Emails:       []string{"alice@example.com"},
		PAT:          "ghp_testtoken1234567890",
	}
	if err := cfg.AddProfile(prof); err != nil {
		t.Fatal(err)
	}
	if err := configMgr.Save(cfg); err != nil {
		t.Fatal(err)
	}

	workDir := filepath.Join(home, "work")
	if err := os.MkdirAll(workDir, 0755); err != nil {
		t.Fatal(err)
	}
	gitMgr, err := git.NewConfigManager()
	if err != nil {
		t.Fatal(err)
	}
	if err := gitMgr.SetupProfile(prof, workDir); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(filepath.Join(home, ".gitconfig"), 0600); err != nil {
		t.Fatal(err)
	}

	ghDir := filepath.Join(home, ".config", "gh")
	if err := os.MkdirAll(ghDir, 0700); err != nil {
		t.Fatal(err)
	}
	configYAML := "version: 1\n"
	hostsYAML := "github.com:\n  user: alice\n  oauth_token: dummy\n"
	for name, content := range map[string]string{"config.yml": configYAML, "hosts.yml": hostsYAML} {
		if err := os.WriteFile(filepath.Join(ghDir, name), []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	return home, workDir
}

func hasCheck(report *Report, status Status, titlePart string) bool {
	for _, c := range report.Checks {
		if c.Status == status && strings.Contains(c.Title, titlePart) {
			return true
		}
	}
	return false
}

func TestRunAtValidConfig(t *testing.T) {
	home, _ := setupValidHome(t)
	report := RunAt(home)
	var rendered strings.Builder
	report.Render(&rendered)
	if !report.OK() || report.Failed != 0 {
		t.Fatalf("expected valid report, got:\n%s", rendered.String())
	}
	if report.Warning != 0 {
		t.Fatalf("expected no warnings, got:\n%s", rendered.String())
	}
	if !hasCheck(report, StatusPass, "~/.gitconfig syntax") ||
		!hasCheck(report, StatusPass, "profile 'work' gitconfig") ||
		!hasCheck(report, StatusPass, "profile 'work' credentials") ||
		!hasCheck(report, StatusPass, "~/.config/gh/config.yml") ||
		!hasCheck(report, StatusPass, "~/.config/gh/hosts.yml") {
		t.Fatalf("missing expected pass checks:\n%s", rendered.String())
	}
}

func TestRunAtDetectsProblems(t *testing.T) {
	home, _ := setupValidHome(t)

	profileConfigPath, err := secrets.ProfileConfigPath("work")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(profileConfigPath, []byte("[user\n"), 0600); err != nil {
		t.Fatal(err)
	}
	credPath, err := secrets.CredentialFilePath("work")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(credPath, []byte("not-a-url\n"), 0644); err != nil {
		t.Fatal(err)
	}
	ghHosts := filepath.Join(home, ".config", "gh", "hosts.yml")
	if err := os.WriteFile(ghHosts, []byte("github.com: [unclosed\n"), 0644); err != nil {
		t.Fatal(err)
	}
	// Secret leaked into global gitconfig.
	globalPath := filepath.Join(home, ".gitconfig")
	f, err := os.OpenFile(globalPath, os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString("\n[url \"https://tester:ghp_leakedtoken123456@github.com/\"]\n\tinsteadOf = https://github.com/\n"); err != nil {
		t.Fatal(err)
	}
	f.Close()

	report := RunAt(home)
	var rendered strings.Builder
	report.Render(&rendered)
	if report.OK() {
		t.Fatalf("expected failures, got:\n%s", rendered.String())
	}
	if !hasCheck(report, StatusFail, "profile 'work' gitconfig") {
		t.Errorf("did not flag invalid profile gitconfig:\n%s", rendered.String())
	}
	if !hasCheck(report, StatusFail, "profile 'work' credentials") {
		t.Errorf("did not flag invalid credentials file:\n%s", rendered.String())
	}
	if !hasCheck(report, StatusFail, "~/.config/gh/hosts.yml") {
		t.Errorf("did not flag invalid gh hosts.yml:\n%s", rendered.String())
	}
	if !hasCheck(report, StatusFail, "~/.gitconfig") {
		t.Errorf("did not flag token in ~/.gitconfig:\n%s", rendered.String())
	}
}
