package secrets

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

var generatedCredentialFileRegex = regexp.MustCompile(`^[a-z0-9_-]+-[0-9a-f]{8}\.git-credentials$`)

// Entry is the credential data written for one profile.
type Entry struct {
	Username string
	Token    string
}

// Store manages per-profile git-credential-store files in
// ~/.config/git/credentials.
type Store struct {
	dir string
}

// NewStore returns a store backed by ~/.config/git/credentials.
func NewStore() (*Store, error) {
	homeDir, err := os.UserHomeDir()
	if err != nil {
		return nil, fmt.Errorf("failed to get home directory: %w", err)
	}
	dir := filepath.Join(homeDir, ".config", "git", "credentials")
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, fmt.Errorf("failed to create credentials directory: %w", err)
	}
	return NewStoreAt(dir), nil
}

// NewStoreAt returns a store backed by the given credentials directory.
func NewStoreAt(dir string) *Store {
	return &Store{dir: dir}
}

// CredentialFilePath returns the per-identity credentials file path for a profile.
func CredentialFilePath(profileName string) (string, error) {
	homeDir, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("failed to get home directory: %w", err)
	}
	return filepath.Join(homeDir, ".config", "git", "credentials", FileKey(profileName)+".git-credentials"), nil
}

// ProfileConfigPath returns the per-identity gitconfig path for a profile.
func ProfileConfigPath(profileName string) (string, error) {
	homeDir, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("failed to get home directory: %w", err)
	}
	return filepath.Join(homeDir, ".config", "git", "profiles", FileKey(profileName)+".gitconfig"), nil
}

// FileKey returns a filesystem-safe, collision-resistant base name for a profile.
func FileKey(profileName string) string {
	base := strings.ToLower(strings.ReplaceAll(profileName, " ", "-"))
	var cleaned strings.Builder
	for _, r := range base {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9', r == '_', r == '-':
			cleaned.WriteRune(r)
		default:
			cleaned.WriteByte('-')
		}
	}
	base = strings.Trim(cleaned.String(), "-")
	if base == "" {
		base = "profile"
	}
	sum := sha256.Sum256([]byte(profileName))
	return fmt.Sprintf("%s-%s", base, hex.EncodeToString(sum[:4]))
}

// SanitizeUsername converts a display/git name into a safe URL userinfo
// username for the credential file and credential.username config key.
func SanitizeUsername(raw string) string {
	raw = strings.TrimSpace(raw)
	var b strings.Builder
	lastDash := false
	for _, r := range raw {
		valid := r >= 'a' && r <= 'z' ||
			r >= 'A' && r <= 'Z' ||
			r >= '0' && r <= '9' ||
			r == '_' || r == '.' || r == '-'
		if valid {
			b.WriteRune(r)
			lastDash = false
			continue
		}
		if !lastDash {
			b.WriteByte('-')
			lastDash = true
		}
	}
	result := strings.Trim(b.String(), "-")
	if result == "" {
		return "git"
	}
	return result
}

// Path returns the credentials file path for a profile in this store.
func (s *Store) Path(profileName string) string {
	return filepath.Join(s.dir, FileKey(profileName)+".git-credentials")
}

// Dir returns the credentials directory backing this store.
func (s *Store) Dir() string {
	return s.dir
}

// Get returns the PAT for a profile, or an empty string if none is stored.
func (s *Store) Get(profileName string) (string, error) {
	data, err := os.ReadFile(s.Path(profileName))
	if err != nil {
		if os.IsNotExist(err) {
			return "", nil
		}
		return "", fmt.Errorf("failed to read credentials file: %w", err)
	}
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		parsed, err := url.Parse(line)
		if err != nil || parsed.User == nil {
			return "", fmt.Errorf("failed to parse credentials file for profile '%s'", profileName)
		}
		password, ok := parsed.User.Password()
		if !ok {
			return "", fmt.Errorf("credentials file for profile '%s' has no password", profileName)
		}
		return password, nil
	}
	return "", nil
}

// Set stores a profile PAT (and its credential username) in its own
// git-credential-store file. An empty token removes the file.
func (s *Store) Set(profileName, username, token string) error {
	unlock, err := s.lock()
	if err != nil {
		return err
	}
	defer unlock()

	if token == "" {
		if err := os.Remove(s.Path(profileName)); err != nil && !os.IsNotExist(err) {
			return fmt.Errorf("failed to remove credentials file: %w", err)
		}
		return nil
	}
	return s.writeUnlocked(profileName, username, token)
}

// Delete removes a profile's credentials file.
func (s *Store) Delete(profileName string) error {
	return s.Set(profileName, "", "")
}

// ReplaceAll syncs the credentials directory to the given profile entries,
// writing one 0600 git-credential-store file per profile and removing
// generated files for profiles that no longer have a token.
func (s *Store) ReplaceAll(entries map[string]Entry) error {
	unlock, err := s.lock()
	if err != nil {
		return err
	}
	defer unlock()

	if err := os.MkdirAll(s.dir, 0700); err != nil {
		return fmt.Errorf("failed to create credentials directory: %w", err)
	}

	desired := make(map[string]bool, len(entries))
	for profileName, entry := range entries {
		if entry.Token == "" {
			continue
		}
		if err := s.writeUnlocked(profileName, entry.Username, entry.Token); err != nil {
			return err
		}
		desired[s.Path(profileName)] = true
	}

	dirEntries, err := os.ReadDir(s.dir)
	if err != nil {
		return fmt.Errorf("failed to list credentials directory: %w", err)
	}
	for _, entry := range dirEntries {
		if entry.IsDir() || !generatedCredentialFileRegex.MatchString(entry.Name()) {
			continue
		}
		fullPath := filepath.Join(s.dir, entry.Name())
		if !desired[fullPath] {
			if err := os.Remove(fullPath); err != nil && !os.IsNotExist(err) {
				return fmt.Errorf("failed to remove stale credentials file: %w", err)
			}
		}
	}
	return nil
}

func (s *Store) writeUnlocked(profileName, username, token string) error {
	if err := os.MkdirAll(s.dir, 0700); err != nil {
		return fmt.Errorf("failed to create credentials directory: %w", err)
	}
	username = SanitizeUsername(username)

	u := &url.URL{
		Scheme: "https",
		Host:   "github.com",
		User:   url.UserPassword(username, token),
	}
	content := u.String() + "\n"

	target := s.Path(profileName)
	tmp, err := os.CreateTemp(s.dir, ".cred-*.tmp")
	if err != nil {
		return fmt.Errorf("failed to create temporary credentials file: %w", err)
	}
	tmpPath := tmp.Name()
	defer os.Remove(tmpPath)

	if err := tmp.Chmod(0600); err != nil {
		tmp.Close()
		return fmt.Errorf("failed to set credentials file permissions: %w", err)
	}
	if _, err := tmp.WriteString(content); err != nil {
		tmp.Close()
		return fmt.Errorf("failed to write credentials file: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return fmt.Errorf("failed to sync credentials file: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("failed to close credentials file: %w", err)
	}
	if err := os.Rename(tmpPath, target); err != nil {
		return fmt.Errorf("failed to replace credentials file: %w", err)
	}
	if err := os.Chmod(target, 0600); err != nil {
		return fmt.Errorf("failed to set credentials file permissions: %w", err)
	}
	return nil
}

func (s *Store) lock() (func(), error) {
	if err := os.MkdirAll(s.dir, 0700); err != nil {
		return nil, fmt.Errorf("failed to create credentials directory: %w", err)
	}

	lockPath := filepath.Join(s.dir, ".gascli.lock")
	for i := 0; i < 100; i++ {
		f, err := os.OpenFile(lockPath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if err == nil {
			_ = f.Close()
			return func() { _ = os.Remove(lockPath) }, nil
		}
		if !os.IsExist(err) {
			return nil, fmt.Errorf("failed to lock credentials store: %w", err)
		}
		if info, statErr := os.Stat(lockPath); statErr == nil && time.Since(info.ModTime()) > 10*time.Second {
			_ = os.Remove(lockPath)
			continue
		}
		time.Sleep(20 * time.Millisecond)
	}
	return nil, fmt.Errorf("timed out waiting for credentials store lock")
}
