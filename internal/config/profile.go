package config

import (
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/calghar/gas-cli/internal/secrets"
)

// Profile represents a GitHub account profile
type Profile struct {
	Name         string   `json:"name"`
	Emails       []string `json:"emails"`
	PrimaryEmail string   `json:"primary_email"`
	GitName      string   `json:"git_name,omitempty"`
	GPGKey       string   `json:"gpg_key,omitempty"`
	SSHKeyPath   string   `json:"ssh_key_path,omitempty"`
	// PAT is populated from the profile's 0600 git-credential-store file and is
	// intentionally never serialized into config.json or exported profiles.
	PAT string `json:"-"`
}

// DirectoryRule represents a directory-to-profile mapping
type DirectoryRule struct {
	Path    string `json:"path"`
	Profile string `json:"profile"`
}

// Config represents the application configuration
type Config struct {
	Profiles       map[string]*Profile `json:"profiles"`
	DirectoryRules []DirectoryRule     `json:"directory_rules"`
	CurrentProfile string              `json:"current_profile"`
}

// ConfigManager handles configuration persistence
type ConfigManager struct {
	configDir  string
	configFile string
	secrets    *secrets.Store
}

type legacyProfile struct {
	Name         string   `json:"name"`
	Emails       []string `json:"emails"`
	PrimaryEmail string   `json:"primary_email"`
	GitName      string   `json:"git_name,omitempty"`
	GPGKey       string   `json:"gpg_key,omitempty"`
	SSHKeyPath   string   `json:"ssh_key_path,omitempty"`
	PAT          string   `json:"pat,omitempty"`
}

type legacyConfig struct {
	Profiles       map[string]*legacyProfile `json:"profiles"`
	DirectoryRules []DirectoryRule           `json:"directory_rules"`
	CurrentProfile string                    `json:"current_profile"`
}

// NewConfigManager creates a new configuration manager
func NewConfigManager() (*ConfigManager, error) {
	homeDir, err := os.UserHomeDir()
	if err != nil {
		return nil, fmt.Errorf("failed to get home directory: %w", err)
	}

	configDir := filepath.Join(homeDir, ".gascli")
	configFile := filepath.Join(configDir, "config.json")

	// Create config directory if it doesn't exist
	if err := os.MkdirAll(configDir, 0700); err != nil {
		return nil, fmt.Errorf("failed to create config directory: %w", err)
	}

	secretStore, err := secrets.NewStore()
	if err != nil {
		return nil, err
	}

	return &ConfigManager{
		configDir:  configDir,
		configFile: configFile,
		secrets:    secretStore,
	}, nil
}

// Load reads the configuration from disk and merges profile PATs from the
// per-identity git-credential-store files. Legacy PATs stored in config.json,
// ~/.gascli/credentials.json, or ~/.gascli/credentials-<profile> are migrated
// automatically.
func (cm *ConfigManager) Load() (*Config, error) {
	// If config file doesn't exist, return empty config
	if _, err := os.Stat(cm.configFile); os.IsNotExist(err) {
		return &Config{
			Profiles:       make(map[string]*Profile),
			DirectoryRules: []DirectoryRule{},
		}, nil
	}

	data, err := os.ReadFile(cm.configFile)
	if err != nil {
		return nil, fmt.Errorf("failed to read config file: %w", err)
	}

	var legacy legacyConfig
	if err := json.Unmarshal(data, &legacy); err != nil {
		return nil, fmt.Errorf("failed to parse config file: %w", err)
	}

	legacyCentralPath := filepath.Join(cm.configDir, "credentials.json")
	legacyCentralTokens := readLegacyCentralStore(legacyCentralPath)

	config := &Config{
		Profiles:       make(map[string]*Profile, len(legacy.Profiles)),
		DirectoryRules: legacy.DirectoryRules,
		CurrentProfile: legacy.CurrentProfile,
	}
	if config.DirectoryRules == nil {
		config.DirectoryRules = []DirectoryRule{}
	}

	migrated := false
	cleanEntries := make(map[string]secrets.Entry)
	for name, lp := range legacy.Profiles {
		if lp == nil {
			continue
		}

		profile := &Profile{
			Name:         lp.Name,
			Emails:       lp.Emails,
			PrimaryEmail: lp.PrimaryEmail,
			GitName:      lp.GitName,
			GPGKey:       lp.GPGKey,
			SSHKeyPath:   lp.SSHKeyPath,
		}
		if profile.Name == "" {
			profile.Name = name
		}

		token, err := cm.secrets.Get(name)
		if err != nil {
			return nil, err
		}
		if token == "" && legacyCentralTokens[name] != "" {
			token = legacyCentralTokens[name]
			migrated = true
		}
		if token == "" && lp.PAT != "" {
			token = lp.PAT
			migrated = true
		} else if lp.PAT != "" {
			// Legacy PAT field must be stripped even if the new store already has a token.
			migrated = true
		}
		if token == "" {
			if legacyToken := readLegacyCredentialFile(cm.configDir, name); legacyToken != "" {
				token = legacyToken
				migrated = true
			}
		}
		if token != "" {
			cleanEntries[name] = secrets.Entry{
				Username: profile.CredentialUsername(),
				Token:    token,
			}
		}
		profile.PAT = token
		config.Profiles[name] = profile
	}

	if migrated {
		if err := cm.secrets.ReplaceAll(cleanEntries); err != nil {
			return nil, fmt.Errorf("failed to migrate credentials: %w", err)
		}
		if err := cm.writeConfig(config); err != nil {
			return nil, fmt.Errorf("failed to rewrite migrated config: %w", err)
		}
		_ = os.Remove(legacyCentralPath)
	}

	return config, nil
}

// Save writes the configuration to disk and syncs profile PATs and credential
// usernames into their per-identity git-credential-store files.
func (cm *ConfigManager) Save(config *Config) error {
	entries := make(map[string]secrets.Entry, len(config.Profiles))
	for name, profile := range config.Profiles {
		if profile == nil {
			continue
		}
		if profile.PAT != "" {
			entries[name] = secrets.Entry{
				Username: profile.CredentialUsername(),
				Token:    profile.PAT,
			}
		}
	}

	if err := cm.secrets.ReplaceAll(entries); err != nil {
		return fmt.Errorf("failed to save credentials: %w", err)
	}
	if err := cm.writeConfig(config); err != nil {
		return fmt.Errorf("failed to save configuration: %w", err)
	}
	_ = os.Remove(filepath.Join(cm.configDir, "credentials.json"))
	return nil
}

func (cm *ConfigManager) writeConfig(config *Config) error {
	data, err := json.MarshalIndent(config, "", "  ")
	if err != nil {
		return fmt.Errorf("failed to marshal config: %w", err)
	}
	data = append(data, '\n')

	tmp, err := os.CreateTemp(cm.configDir, ".config-*.tmp")
	if err != nil {
		return fmt.Errorf("failed to create temporary config file: %w", err)
	}
	tmpPath := tmp.Name()
	defer os.Remove(tmpPath)

	if err := tmp.Chmod(0600); err != nil {
		tmp.Close()
		return fmt.Errorf("failed to set config file permissions: %w", err)
	}
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return fmt.Errorf("failed to write config file: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return fmt.Errorf("failed to sync config file: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("failed to close config file: %w", err)
	}
	if err := os.Rename(tmpPath, cm.configFile); err != nil {
		return fmt.Errorf("failed to replace config file: %w", err)
	}
	return nil
}

func readLegacyCredentialFile(configDir, profileName string) string {
	data, err := os.ReadFile(filepath.Join(configDir, "credentials-"+profileName))
	if err != nil {
		return ""
	}
	return parseCredentialURL(strings.TrimSpace(string(data)))
}

func readLegacyCentralStore(path string) map[string]string {
	data, err := os.ReadFile(path)
	if err != nil {
		return map[string]string{}
	}
	var payload struct {
		Tokens map[string]string `json:"tokens"`
	}
	if err := json.Unmarshal(data, &payload); err != nil || payload.Tokens == nil {
		return map[string]string{}
	}
	return payload.Tokens
}

func parseCredentialURL(raw string) string {
	parsed, err := url.Parse(raw)
	if err != nil || parsed.User == nil {
		return ""
	}
	password, ok := parsed.User.Password()
	if !ok {
		return ""
	}
	return password
}

var (
	profileNameRegex = regexp.MustCompile(`^[A-Za-z0-9_]+$`)
	emailRegex       = regexp.MustCompile(`^[a-zA-Z0-9._%+-]+@[a-zA-Z0-9.-]+\.[a-zA-Z]{2,}$`)
	gpgKeyRegex      = regexp.MustCompile(`^[A-Fa-f0-9]{8,}$`)
)

// CredentialUsername returns the GitHub HTTPS credential username for this
// profile. It follows GitName when set and falls back to the profile name, so
// updating either keeps git-credential-store data in sync.
func (p *Profile) CredentialUsername() string {
	name := p.GitName
	if strings.TrimSpace(name) == "" {
		name = p.Name
	}
	return secrets.SanitizeUsername(name)
}

// Validate validates a profile
func (p *Profile) Validate() error {
	if p.Name == "" {
		return fmt.Errorf("profile name cannot be empty")
	}
	if !profileNameRegex.MatchString(p.Name) {
		return fmt.Errorf("invalid profile name '%s': use only letters, numbers, and underscores", p.Name)
	}

	if p.PrimaryEmail != "" && !isValidEmail(p.PrimaryEmail) {
		return fmt.Errorf("invalid email format: %s", p.PrimaryEmail)
	}

	// Validate all emails
	for _, email := range p.Emails {
		if !isValidEmail(email) {
			return fmt.Errorf("invalid email format: %s", email)
		}
	}

	// Validate GPG key format if provided
	if p.GPGKey != "" && !isValidGPGKey(p.GPGKey) {
		return fmt.Errorf("invalid GPG key format: %s (expected 8+ hexadecimal characters)", p.GPGKey)
	}

	if strings.ContainsAny(p.GitName, "\r\n\x00") {
		return fmt.Errorf("invalid git name: must not contain newlines or control characters")
	}

	if p.PAT != "" && strings.ContainsAny(p.PAT, " \t\r\n") {
		return fmt.Errorf("invalid PAT: must not contain whitespace or control characters")
	}

	return nil
}

// isValidEmail validates email format
func isValidEmail(email string) bool {
	return emailRegex.MatchString(email)
}

// isValidGPGKey validates GPG key format
func isValidGPGKey(key string) bool {
	return gpgKeyRegex.MatchString(key)
}

// AddProfile adds or updates a profile
func (c *Config) AddProfile(profile *Profile) error {
	if err := profile.Validate(); err != nil {
		return err
	}

	// Ensure emails list contains primary email when set
	if profile.PrimaryEmail != "" {
		found := false
		for _, email := range profile.Emails {
			if email == profile.PrimaryEmail {
				found = true
				break
			}
		}
		if !found {
			profile.Emails = append([]string{profile.PrimaryEmail}, profile.Emails...)
		}
	}

	c.Profiles[profile.Name] = profile
	return nil
}

// GetProfile retrieves a profile by name
func (c *Config) GetProfile(name string) (*Profile, error) {
	profile, exists := c.Profiles[name]
	if !exists {
		return nil, fmt.Errorf("profile '%s' not found", name)
	}
	return profile, nil
}

// GetProfileByGitName returns the profile whose GitName matches, or empty string if none.
func (c *Config) GetProfileByGitName(gitName string) (string, *Profile) {
	for name, profile := range c.Profiles {
		if profile.GitName == gitName {
			return name, profile
		}
	}
	return "", nil
}

// GetProfileByGitNameOrName returns the profile whose GitName or profile name matches.
func (c *Config) GetProfileByGitNameOrName(gitName string) (string, *Profile) {
	// Prefer git-name match
	if name, p := c.GetProfileByGitName(gitName); p != nil {
		return name, p
	}
	// Fall back to profile name match (e.g. profile "blockhack31" for GitHub user blockhack31)
	if p, err := c.GetProfile(gitName); err == nil {
		return gitName, p
	}
	return "", nil
}

// ProfileNames returns all profile names in deterministic order.
func (c *Config) ProfileNames() []string {
	names := make([]string, 0, len(c.Profiles))
	for name := range c.Profiles {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

// RemoveProfile removes a profile by name
func (c *Config) RemoveProfile(name string) error {
	if _, exists := c.Profiles[name]; !exists {
		return fmt.Errorf("profile '%s' not found", name)
	}

	delete(c.Profiles, name)

	// Remove associated directory rules
	var updatedRules []DirectoryRule
	for _, rule := range c.DirectoryRules {
		if rule.Profile != name {
			updatedRules = append(updatedRules, rule)
		}
	}
	c.DirectoryRules = updatedRules

	// Clear current profile if it's the one being removed
	if c.CurrentProfile == name {
		c.CurrentProfile = ""
	}

	return nil
}

// AddEmail adds an email to a profile
func (c *Config) AddEmail(profileName, email string) error {
	profile, err := c.GetProfile(profileName)
	if err != nil {
		return err
	}

	if !isValidEmail(email) {
		return fmt.Errorf("invalid email format: %s", email)
	}

	// Check if email already exists
	for _, e := range profile.Emails {
		if e == email {
			return fmt.Errorf("email '%s' already exists in profile '%s'", email, profileName)
		}
	}

	profile.Emails = append(profile.Emails, email)
	// Set as primary when adding first email
	if profile.PrimaryEmail == "" {
		profile.PrimaryEmail = email
	}
	return nil
}

// RemoveEmail removes an email from a profile
func (c *Config) RemoveEmail(profileName, email string) error {
	profile, err := c.GetProfile(profileName)
	if err != nil {
		return err
	}

	if email == profile.PrimaryEmail {
		return fmt.Errorf("cannot remove primary email; set a different primary email first")
	}

	var updatedEmails []string
	found := false
	for _, e := range profile.Emails {
		if e != email {
			updatedEmails = append(updatedEmails, e)
		} else {
			found = true
		}
	}

	if !found {
		return fmt.Errorf("email '%s' not found in profile '%s'", email, profileName)
	}

	profile.Emails = updatedEmails
	return nil
}

// AddDirectoryRule adds a directory-to-profile mapping
func (c *Config) AddDirectoryRule(path, profileName string) error {
	if _, err := c.GetProfile(profileName); err != nil {
		return err
	}

	// Convert to absolute path
	absPath, err := filepath.Abs(path)
	if err != nil {
		return fmt.Errorf("failed to resolve absolute path: %w", err)
	}

	// Check if rule already exists and update it
	for i, rule := range c.DirectoryRules {
		if rule.Path == absPath {
			c.DirectoryRules[i].Profile = profileName
			return nil
		}
	}

	// Add new rule
	c.DirectoryRules = append(c.DirectoryRules, DirectoryRule{
		Path:    absPath,
		Profile: profileName,
	})

	return nil
}

// RemoveDirectoryRule removes a directory rule
func (c *Config) RemoveDirectoryRule(path string) error {
	absPath, err := filepath.Abs(path)
	if err != nil {
		return fmt.Errorf("failed to resolve absolute path: %w", err)
	}

	var updatedRules []DirectoryRule
	found := false
	for _, rule := range c.DirectoryRules {
		if rule.Path != absPath {
			updatedRules = append(updatedRules, rule)
		} else {
			found = true
		}
	}

	if !found {
		return fmt.Errorf("directory rule for '%s' not found", absPath)
	}

	c.DirectoryRules = updatedRules
	return nil
}

// GetProfileForDirectory returns the profile name for a given directory
func (c *Config) GetProfileForDirectory(dir string) (string, error) {
	absDir, err := filepath.Abs(dir)
	if err != nil {
		return "", fmt.Errorf("failed to resolve absolute path: %w", err)
	}

	// Check for exact match first
	for _, rule := range c.DirectoryRules {
		if rule.Path == absDir {
			return rule.Profile, nil
		}
	}

	// Check for parent directory matches (longest match wins)
	bestMatch := ""
	bestLength := 0

	for _, rule := range c.DirectoryRules {
		cleanRule := filepath.Clean(rule.Path)
		if len(cleanRule) > bestLength && hasPathPrefix(absDir, cleanRule) {
			bestMatch = rule.Profile
			bestLength = len(cleanRule)
		}
	}

	if bestMatch != "" {
		return bestMatch, nil
	}

	return "", fmt.Errorf("no profile configured for directory: %s", absDir)
}

func hasPathPrefix(path, prefix string) bool {
	path = filepath.Clean(path)
	prefix = filepath.Clean(prefix)
	if path == prefix {
		return true
	}
	rel, err := filepath.Rel(prefix, path)
	if err != nil {
		return false
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}
