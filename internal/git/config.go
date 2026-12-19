package git

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"

	"github.com/calghar/gas-cli/internal/config"
	"github.com/calghar/gas-cli/internal/secrets"
)

// ConfigManager manages Git configuration
type ConfigManager struct {
	homeDir string
}

// NewConfigManager creates a new Git configuration manager
func NewConfigManager() (*ConfigManager, error) {
	homeDir, err := os.UserHomeDir()
	if err != nil {
		return nil, fmt.Errorf("failed to get home directory: %w", err)
	}

	return &ConfigManager{
		homeDir: homeDir,
	}, nil
}

func shellSingleQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

func credentialStoreHelper(profileName string) (string, error) {
	credPath, err := secrets.CredentialFilePath(profileName)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("store --file %s", shellSingleQuote(credPath)), nil
}

func quoteConfigValue(v string) string {
	v = strings.ReplaceAll(v, `\`, `\\`)
	v = strings.ReplaceAll(v, `"`, `\"`)
	v = strings.ReplaceAll(v, "\n", `\n`)
	v = strings.ReplaceAll(v, "\r", `\r`)
	v = strings.ReplaceAll(v, "\t", `\t`)
	return `"` + v + `"`
}

// SetupProfile creates a per-identity gitconfig file with credential.username
// and a git-credential-store helper pointing at the profile's 0600 credentials
// file, then binds it to directoryPath via includeIf when provided.
func (gm *ConfigManager) SetupProfile(profile *config.Profile, directoryPath string) error {
	profileConfigPath, err := secrets.ProfileConfigPath(profile.Name)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(profileConfigPath), 0700); err != nil {
		return fmt.Errorf("failed to create profiles directory: %w", err)
	}

	helperValue, err := credentialStoreHelper(profile.Name)
	if err != nil {
		return err
	}

	var configContent strings.Builder
	fmt.Fprintf(&configContent, "# Git configuration for profile: %s\n", profile.Name)

	if profile.PrimaryEmail != "" || profile.GitName != "" || profile.GPGKey != "" {
		configContent.WriteString("[user]\n")
		if profile.PrimaryEmail != "" {
			fmt.Fprintf(&configContent, "\temail = %s\n", quoteConfigValue(profile.PrimaryEmail))
		}
		if profile.GitName != "" {
			fmt.Fprintf(&configContent, "\tname = %s\n", quoteConfigValue(profile.GitName))
		}
		if profile.GPGKey != "" {
			fmt.Fprintf(&configContent, "\tsigningkey = %s\n", quoteConfigValue(profile.GPGKey))
		}
	}

	// GPG signing configuration
	if profile.GPGKey != "" {
		configContent.WriteString("[commit]\n")
		configContent.WriteString("\tgpgsign = true\n")
	}

	configContent.WriteString("[credential \"https://github.com\"]\n")
	fmt.Fprintf(&configContent, "\tusername = %s\n", quoteConfigValue(profile.CredentialUsername()))
	configContent.WriteString("\thelper =\n")
	fmt.Fprintf(&configContent, "\thelper = %s\n", quoteConfigValue(helperValue))

	if err := writeFileAtomic(profileConfigPath, []byte(configContent.String()), 0600); err != nil {
		return fmt.Errorf("failed to write profile config: %w", err)
	}

	// Add includeIf directive to global gitconfig
	if directoryPath != "" {
		includeIfSection, err := includeIfKey(directoryPath)
		if err != nil {
			return err
		}

		existingPath := gm.getGlobalConfig(includeIfSection)
		if existingPath != profileConfigPath {
			if err := gm.setGlobalConfig(includeIfSection, profileConfigPath); err != nil {
				return fmt.Errorf("failed to set includeIf directive: %w", err)
			}
		}
	}

	// Remove stale per-profile config/credential files from older layouts.
	_ = os.Remove(filepath.Join(gm.homeDir, fmt.Sprintf(".gitconfig-%s", profile.Name)))
	_ = os.Remove(filepath.Join(gm.homeDir, ".gascli", fmt.Sprintf("credentials-%s", profile.Name)))

	return nil
}

// SetupAllProfiles sets up includeIf directives for all directory rules.
// Broader rules are applied first so narrower rules win when includeIf
// directives are evaluated in order by Git.
func (gm *ConfigManager) SetupAllProfiles(cfg *config.Config) error {
	rules := append([]config.DirectoryRule{}, cfg.DirectoryRules...)
	sort.SliceStable(rules, func(i, j int) bool {
		return len(filepath.Clean(rules[i].Path)) < len(filepath.Clean(rules[j].Path))
	})

	for _, rule := range rules {
		profile, err := cfg.GetProfile(rule.Profile)
		if err != nil {
			return fmt.Errorf("failed to get profile %s: %w", rule.Profile, err)
		}

		if err := gm.SetupProfile(profile, rule.Path); err != nil {
			return fmt.Errorf("failed to setup profile %s: %w", profile.Name, err)
		}
	}

	// Also refresh profile config files for profiles without directory rules
	// so credential helpers and stale legacy credential files are updated.
	for _, name := range cfg.ProfileNames() {
		profile, err := cfg.GetProfile(name)
		if err != nil {
			continue
		}
		if err := gm.SetupProfile(profile, ""); err != nil {
			return fmt.Errorf("failed to setup profile %s: %w", profile.Name, err)
		}
	}

	return nil
}

// SwitchProfile manually switches to a profile globally (for non-directory-based switching)
func (gm *ConfigManager) SwitchProfile(profile *config.Profile) error {
	if err := gm.SetupProfile(profile, ""); err != nil {
		return fmt.Errorf("failed to setup profile config: %w", err)
	}

	// Set global user.email
	if err := gm.setGlobalConfig("user.email", profile.PrimaryEmail); err != nil {
		return fmt.Errorf("failed to set email: %w", err)
	}

	// Set global user.name if specified, otherwise clear stale value
	if profile.GitName != "" {
		if err := gm.setGlobalConfig("user.name", profile.GitName); err != nil {
			return fmt.Errorf("failed to set name: %w", err)
		}
	} else {
		_ = gm.unsetGlobalConfig("user.name")
	}

	// GPG signing
	if profile.GPGKey != "" {
		if err := gm.setGlobalConfig("user.signingkey", profile.GPGKey); err != nil {
			return fmt.Errorf("failed to set GPG key: %w", err)
		}
		if err := gm.setGlobalConfig("commit.gpgsign", "true"); err != nil {
			return fmt.Errorf("failed to enable GPG signing: %w", err)
		}
	} else {
		_ = gm.unsetGlobalConfig("commit.gpgsign")
		_ = gm.unsetGlobalConfig("user.signingkey")
	}

	if err := gm.setGlobalCredentialHelper(profile); err != nil {
		return fmt.Errorf("failed to configure credential helper: %w", err)
	}

	return nil
}

// SetRepoCredentialHelper configures the repo-local GitHub credential username
// and helper so HTTPS auth resolves the PAT from the profile's 0600 credentials
// file.
func SetRepoCredentialHelper(dir string, profile *config.Profile) error {
	helperValue, err := credentialStoreHelper(profile.Name)
	if err != nil {
		return err
	}
	usernameKey := "credential.https://github.com.username"
	helperKey := "credential.https://github.com.helper"
	if err := runGitConfigInDir(dir, "--replace-all", usernameKey, profile.CredentialUsername()); err != nil {
		return err
	}
	if err := runGitConfigInDir(dir, "--replace-all", helperKey, ""); err != nil {
		return err
	}
	return runGitConfigInDir(dir, "--add", helperKey, helperValue)
}

func runGitConfigInDir(dir string, args ...string) error {
	fullArgs := append([]string{"config", "--local"}, args...)
	cmd := exec.Command("git", fullArgs...)
	cmd.Dir = dir
	if output, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("git config failed: %w\n%s", err, string(output))
	}
	return nil
}

func (gm *ConfigManager) setGlobalCredentialHelper(profile *config.Profile) error {
	helperValue, err := credentialStoreHelper(profile.Name)
	if err != nil {
		return err
	}
	usernameKey := "credential.https://github.com.username"
	helperKey := "credential.https://github.com.helper"
	if err := gm.setGlobalConfig(usernameKey, profile.CredentialUsername()); err != nil {
		return err
	}
	if err := gm.runGlobalConfig("--replace-all", helperKey, ""); err != nil {
		return err
	}
	return gm.runGlobalConfig("--add", helperKey, helperValue)
}

// GetCurrentConfig returns the current git configuration
func (gm *ConfigManager) GetCurrentConfig() (email, name, signingKey string, gpgEnabled bool) {
	email = gm.getGlobalConfig("user.email")
	name = gm.getGlobalConfig("user.name")
	signingKey = gm.getGlobalConfig("user.signingkey")
	gpgSign := gm.getGlobalConfig("commit.gpgsign")
	gpgEnabled = strings.ToLower(gpgSign) == "true"

	return
}

// setGlobalConfig sets a global git configuration value
func (gm *ConfigManager) setGlobalConfig(key, value string) error {
	if err := gm.runGlobalConfig(key, value); err != nil {
		return err
	}
	return nil
}

func (gm *ConfigManager) runGlobalConfig(args ...string) error {
	fullArgs := append([]string{"config", "--global"}, args...)
	cmd := exec.Command("git", fullArgs...)
	if output, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("git config failed: %w\n%s", err, string(output))
	}
	return nil
}

// unsetGlobalConfig unsets a global git configuration value
func (gm *ConfigManager) unsetGlobalConfig(key string) error {
	cmd := exec.Command("git", "config", "--global", "--unset", key)
	_ = cmd.Run() // Ignore errors (key might not exist)
	return nil
}

// getGlobalConfig gets a global git configuration value
func (gm *ConfigManager) getGlobalConfig(key string) string {
	cmd := exec.Command("git", "config", "--global", "--get", key)
	output, err := cmd.Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(output))
}

// RemoveIncludeIf removes the includeIf directive for a directory rule.
func (gm *ConfigManager) RemoveIncludeIf(directoryPath string) error {
	includeIfSection, err := includeIfKey(directoryPath)
	if err != nil {
		return err
	}
	if gm.getGlobalConfig(includeIfSection) == "" {
		return nil
	}
	if err := gm.runGlobalConfig("--unset-all", includeIfSection); err != nil {
		return fmt.Errorf("failed to remove includeIf directive: %w", err)
	}
	return nil
}

// RemoveProfileConfig removes a profile's gitconfig file, credentials file,
// and includeIf directives pointing at that profile.
func (gm *ConfigManager) RemoveProfileConfig(profileName string) error {
	profileConfigPath, err := secrets.ProfileConfigPath(profileName)
	if err != nil {
		return err
	}
	if err := os.Remove(profileConfigPath); err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("failed to remove profile config: %w", err)
	}

	if credPath, err := secrets.CredentialFilePath(profileName); err == nil {
		_ = os.Remove(credPath)
	}

	// Remove legacy profile/credentials files from older layouts.
	legacyProfilePath := filepath.Join(gm.homeDir, fmt.Sprintf(".gitconfig-%s", profileName))
	_ = os.Remove(legacyProfilePath)
	legacyCredFile := filepath.Join(gm.homeDir, ".gascli", fmt.Sprintf("credentials-%s", profileName))
	_ = os.Remove(legacyCredFile)

	if err := gm.removeIncludeIfPointingTo(profileConfigPath); err != nil {
		return err
	}
	if err := gm.removeIncludeIfPointingTo(legacyProfilePath); err != nil {
		return err
	}

	return nil
}

func (gm *ConfigManager) removeIncludeIfPointingTo(target string) error {
	cmd := exec.Command("git", "config", "--global", "--get-regexp", `^includeIf\.gitdir:.*\.path$`)
	output, err := cmd.Output()
	if err != nil {
		// Exit status 1 means no matching entries.
		return nil
	}
	for _, line := range strings.Split(strings.TrimSpace(string(output)), "\n") {
		if line == "" || !strings.HasSuffix(line, " "+target) {
			continue
		}
		key := strings.TrimSuffix(line, " "+target)
		if err := gm.runGlobalConfig("--unset-all", key); err != nil {
			return fmt.Errorf("failed to remove includeIf directive: %w", err)
		}
	}
	return nil
}

func includeIfKey(directoryPath string) (string, error) {
	absPath, err := filepath.Abs(directoryPath)
	if err != nil {
		return "", fmt.Errorf("failed to resolve absolute path: %w", err)
	}
	absPath = filepath.ToSlash(absPath)
	if !strings.HasSuffix(absPath, "/") {
		absPath += "/"
	}
	return fmt.Sprintf("includeIf.gitdir:%s.path", absPath), nil
}

// CheckGitInstalled verifies that git is installed
func CheckGitInstalled() error {
	cmd := exec.Command("git", "--version")
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("git is not installed or not in PATH")
	}
	return nil
}

func writeFileAtomic(path string, data []byte, perm os.FileMode) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), ".gascli-*.tmp")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	defer os.Remove(tmpPath)
	if err := tmp.Chmod(perm); err != nil {
		tmp.Close()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmpPath, path)
}
