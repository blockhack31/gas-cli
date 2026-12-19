// Package doctor validates gascli, Git, credentials, and GitHub CLI configuration files.
package doctor

import (
	"encoding/json"
	"fmt"
	"io"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/calghar/gas-cli/internal/config"
	"github.com/calghar/gas-cli/internal/secrets"
)

// Status is the outcome of a single doctor check.
type Status int

const (
	// StatusPass means the check succeeded.
	StatusPass Status = iota
	// StatusWarn means the check found something worth attention but not a fatal error.
	StatusWarn
	// StatusFail means the check found an invalid or inconsistent configuration.
	StatusFail
)

// Check represents one diagnostic result.
type Check struct {
	Status Status
	Title  string
	Detail string
}

// Report collects diagnostic results.
type Report struct {
	Checks  []Check
	Passed  int
	Warning int
	Failed  int
}

var (
	tokenRegex = regexp.MustCompile(`(gh[pousr]_[A-Za-z0-9_]{10,}|github_pat_[A-Za-z0-9_]{10,})`)
	urlCredsRe = regexp.MustCompile(`https?://[^\s/@:]+:[^\s/@]+@`)
	quotedFile = regexp.MustCompile(`--file(?:=|\s+)'([^']+)'`)
	plainFile  = regexp.MustCompile(`--file(?:=|\s+)(\S+)`)
)

// Add records a check result.
func (r *Report) Add(status Status, title, detail string) {
	r.Checks = append(r.Checks, Check{Status: status, Title: title, Detail: detail})
	switch status {
	case StatusPass:
		r.Passed++
	case StatusWarn:
		r.Warning++
	case StatusFail:
		r.Failed++
	}
}

// OK reports whether there were no failed checks.
func (r *Report) OK() bool {
	return r.Failed == 0
}

// Render writes a human-readable report.
func (r *Report) Render(w io.Writer) {
	for _, check := range r.Checks {
		icon := "✓"
		switch check.Status {
		case StatusWarn:
			icon = "⚠"
		case StatusFail:
			icon = "✗"
		}
		if check.Detail != "" {
			fmt.Fprintf(w, "%s %s: %s\n", icon, check.Title, check.Detail)
		} else {
			fmt.Fprintf(w, "%s %s\n", icon, check.Title)
		}
	}
	fmt.Fprintf(w, "\nSummary: %d passed, %d warnings, %d failed\n", r.Passed, r.Warning, r.Failed)
}

// Run validates configuration files under the current user's home directory.
func Run() (*Report, error) {
	homeDir, err := os.UserHomeDir()
	if err != nil {
		return nil, fmt.Errorf("failed to get home directory: %w", err)
	}
	return RunAt(homeDir), nil
}

// RunAt validates configuration files under homeDir.
func RunAt(homeDir string) *Report {
	report := &Report{}

	profiles, profileConfigDir, credentialsDir := checkGascliConfig(report, homeDir)
	checkGlobalGitConfig(report, homeDir)
	expectedProfiles, expectedCreds := checkProfiles(report, homeDir, profiles, profileConfigDir, credentialsDir)
	checkOrphans(report, homeDir, profileConfigDir, credentialsDir, expectedProfiles, expectedCreds)
	checkLegacyFiles(report, homeDir)
	checkGHConfig(report, homeDir)

	return report
}

func checkGascliConfig(r *Report, homeDir string) (map[string]*config.Profile, string, string) {
	configDir := filepath.Join(homeDir, ".gascli")
	configFile := filepath.Join(configDir, "config.json")
	profileConfigDir := filepath.Join(homeDir, ".config", "git", "profiles")
	credentialsDir := filepath.Join(homeDir, ".config", "git", "credentials")

	profiles := map[string]*config.Profile{}
	data, err := os.ReadFile(configFile)
	if err != nil {
		if os.IsNotExist(err) {
			r.Add(StatusWarn, "~/.gascli/config.json", "not found")
		} else {
			r.Add(StatusFail, "~/.gascli/config.json", err.Error())
		}
		return profiles, profileConfigDir, credentialsDir
	}

	var cfg config.Config
	if err := json.Unmarshal(data, &cfg); err != nil {
		r.Add(StatusFail, "~/.gascli/config.json", "invalid JSON: "+err.Error())
		return profiles, profileConfigDir, credentialsDir
	}
	r.Add(StatusPass, "~/.gascli/config.json", fmt.Sprintf("valid JSON, %d profiles", len(cfg.Profiles)))

	var raw struct {
		Profiles map[string]map[string]json.RawMessage `json:"profiles"`
	}
	if err := json.Unmarshal(data, &raw); err == nil {
		for name, fields := range raw.Profiles {
			if _, ok := fields["pat"]; ok {
				r.Add(StatusFail, "~/.gascli/config.json", fmt.Sprintf("profile '%s' contains legacy pat field", name))
			}
		}
	}

	for _, rule := range cfg.DirectoryRules {
		if _, err := cfg.GetProfile(rule.Profile); err != nil {
			r.Add(StatusFail, "directory rule", fmt.Sprintf("%s references missing profile '%s'", rule.Path, rule.Profile))
		}
		if _, err := os.Stat(rule.Path); os.IsNotExist(err) {
			r.Add(StatusWarn, "directory rule", fmt.Sprintf("%s does not exist (profile '%s')", rule.Path, rule.Profile))
		}
	}

	if cfg.Profiles == nil {
		cfg.Profiles = map[string]*config.Profile{}
	}
	for _, name := range cfg.ProfileNames() {
		if p := cfg.Profiles[name]; p != nil {
			profiles[name] = p
		}
	}
	return profiles, profileConfigDir, credentialsDir
}

func checkGlobalGitConfig(r *Report, homeDir string) {
	globalPath := filepath.Join(homeDir, ".gitconfig")
	data, err := os.ReadFile(globalPath)
	if err != nil {
		if os.IsNotExist(err) {
			r.Add(StatusWarn, "~/.gitconfig", "not found")
		} else {
			r.Add(StatusFail, "~/.gitconfig", err.Error())
		}
		return
	}

	listOut, err := gitConfigList(globalPath)
	if err != nil {
		r.Add(StatusFail, "~/.gitconfig syntax", err.Error())
	} else {
		r.Add(StatusPass, "~/.gitconfig syntax", "valid")
		checkIncludeIfPaths(r, listOut)
	}
	scanSecrets(r, "~/.gitconfig", data)

	if info, err := os.Stat(globalPath); err == nil && info.Mode().Perm()&0077 != 0 {
		r.Add(StatusWarn, "~/.gitconfig permissions", fmt.Sprintf("mode %o (recommend 600)", info.Mode().Perm()))
	}
}

func checkIncludeIfPaths(r *Report, listOut string) {
	for _, line := range strings.Split(listOut, "\n") {
		key, value, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		lowerKey := strings.ToLower(key)
		if !strings.HasPrefix(lowerKey, "includeif.gitdir:") || !strings.HasSuffix(lowerKey, ".path") {
			continue
		}
		target := value
		if target == "" {
			r.Add(StatusFail, "includeIf target", fmt.Sprintf("%s has empty path", key))
			continue
		}
		if info, err := os.Stat(target); err != nil {
			r.Add(StatusFail, "includeIf target", fmt.Sprintf("%s -> %s (missing)", key, target))
			continue
		} else if info.IsDir() {
			r.Add(StatusFail, "includeIf target", fmt.Sprintf("%s -> %s (is a directory)", key, target))
			continue
		}
		if _, err := gitConfigList(target); err != nil {
			r.Add(StatusFail, "includeIf target", fmt.Sprintf("%s -> %s (%v)", key, target, err))
			continue
		}
		r.Add(StatusPass, "includeIf target", fmt.Sprintf("%s -> %s", key, target))
	}
}

func checkProfiles(r *Report, homeDir string, profiles map[string]*config.Profile, profileConfigDir, credentialsDir string) (map[string]bool, map[string]bool) {
	expectedProfiles := map[string]bool{}
	expectedCreds := map[string]bool{}

	names := make([]string, 0, len(profiles))
	for name := range profiles {
		names = append(names, name)
	}
	sort.Strings(names)

	for _, name := range names {
		p := profiles[name]
		if p == nil {
			continue
		}
		if err := p.Validate(); err != nil {
			r.Add(StatusFail, fmt.Sprintf("profile '%s' validation", name), err.Error())
		}

		profileConfigPath := filepath.Join(profileConfigDir, secrets.FileKey(name)+".gitconfig")
		expectedProfiles[profileConfigPath] = true
		expectedUser := p.CredentialUsername()

		_, configOK := checkProfileGitConfig(r, name, profileConfigPath, expectedUser)

		credPath := filepath.Join(credentialsDir, secrets.FileKey(name)+".git-credentials")
		credExists := false
		if _, err := os.Stat(credPath); err == nil {
			credExists = true
			expectedCreds[credPath] = true
		}
		_ = configOK

		if credExists {
			checkCredentialFile(r, name, credPath, expectedUser, p.PrimaryEmail)
		} else {
			r.Add(StatusWarn, fmt.Sprintf("profile '%s' credentials", name), "no .git-credentials file (no PAT configured for this profile)")
		}
	}

	return expectedProfiles, expectedCreds
}

func checkProfileGitConfig(r *Report, name, path, expectedUser string) (string, bool) {
	info, err := os.Stat(path)
	if err != nil {
		r.Add(StatusFail, fmt.Sprintf("profile '%s' gitconfig", name), fmt.Sprintf("%s missing", path))
		return "", false
	}
	listOut, err := gitConfigList(path)
	if err != nil {
		r.Add(StatusFail, fmt.Sprintf("profile '%s' gitconfig", name), "invalid syntax: "+err.Error())
		return "", false
	}

	ok := true
	if perm := info.Mode().Perm(); perm&0077 != 0 {
		r.Add(StatusFail, fmt.Sprintf("profile '%s' gitconfig", name), fmt.Sprintf("insecure permissions %o (want 600)", perm))
		ok = false
	}
	data, _ := os.ReadFile(path)
	if lines := secretLines(data); len(lines) > 0 {
		r.Add(StatusFail, fmt.Sprintf("profile '%s' gitconfig", name), fmt.Sprintf("token-like secret on line(s) %s", joinInts(lines)))
		ok = false
	}

	cuser, _ := gitConfigGet(path, "credential.https://github.com.username")
	if cuser == "" {
		r.Add(StatusFail, fmt.Sprintf("profile '%s' gitconfig", name), "missing credential.https://github.com.username")
		ok = false
	} else if cuser != expectedUser {
		r.Add(StatusFail, fmt.Sprintf("profile '%s' gitconfig", name), fmt.Sprintf("credential.username %q != expected %q", cuser, expectedUser))
		ok = false
	}

	helpers := gitConfigGetAll(path, "credential.https://github.com.helper")
	storePath := ""
	for _, h := range helpers {
		if p := parseStoreFile(h); p != "" {
			storePath = p
		}
	}
	expectedStore := filepath.Join(filepath.Dir(path), "..", "credentials", secrets.FileKey(name)+".git-credentials")
	if storePath == "" {
		r.Add(StatusFail, fmt.Sprintf("profile '%s' gitconfig", name), "missing store --file credential helper")
		ok = false
	} else {
		absStore, _ := filepath.Abs(storePath)
		absExpected, _ := filepath.Abs(expectedStore)
		if absStore != absExpected {
			r.Add(StatusFail, fmt.Sprintf("profile '%s' gitconfig", name), fmt.Sprintf("helper points to %s, expected %s", storePath, absExpected))
			ok = false
		}
	}

	if !hasBlankHelperReset(listOut) {
		r.Add(StatusWarn, fmt.Sprintf("profile '%s' gitconfig", name), "missing blank helper = reset (inherited credential helpers may interfere)")
	}

	if ok {
		detail := fmt.Sprintf("valid, mode 600, credential.username=%s", cuser)
		r.Add(StatusPass, fmt.Sprintf("profile '%s' gitconfig", name), detail)
		return detail, true
	}
	return "", false
}

func checkCredentialFile(r *Report, name, path, expectedUser, email string) {
	info, err := os.Stat(path)
	if err != nil {
		r.Add(StatusFail, fmt.Sprintf("profile '%s' credentials", name), err.Error())
		return
	}
	ok := true
	if perm := info.Mode().Perm(); perm&0077 != 0 {
		r.Add(StatusFail, fmt.Sprintf("profile '%s' credentials", name), fmt.Sprintf("insecure permissions %o (want 600)", perm))
		ok = false
	}
	data, err := os.ReadFile(path)
	if err != nil {
		r.Add(StatusFail, fmt.Sprintf("profile '%s' credentials", name), err.Error())
		return
	}
	lines := nonEmptyLines(string(data))
	if len(lines) != 1 {
		r.Add(StatusFail, fmt.Sprintf("profile '%s' credentials", name), fmt.Sprintf("expected 1 credential line, found %d", len(lines)))
		return
	}
	parsed, err := url.Parse(lines[0])
	if err != nil || parsed.Scheme != "https" || !strings.EqualFold(parsed.Hostname(), "github.com") || parsed.User == nil {
		r.Add(StatusFail, fmt.Sprintf("profile '%s' credentials", name), "invalid credential URL format (want https://<user>:<PAT>@github.com)")
		return
	}
	username := parsed.User.Username()
	_, hasPassword := parsed.User.Password()
	if username == "" || !hasPassword {
		r.Add(StatusFail, fmt.Sprintf("profile '%s' credentials", name), "credential URL missing username or PAT")
		return
	}
	if username != expectedUser {
		r.Add(StatusFail, fmt.Sprintf("profile '%s' credentials", name), fmt.Sprintf("username %q != expected %q", username, expectedUser))
		ok = false
	}
	if ok {
		detail := fmt.Sprintf("valid, mode 600, username=%s", username)
		if email != "" {
			detail += ", profile email=" + email
		}
		r.Add(StatusPass, fmt.Sprintf("profile '%s' credentials", name), detail)
	}
}

func checkOrphans(r *Report, homeDir, profileConfigDir, credentialsDir string, expectedProfiles, expectedCreds map[string]bool) {
	if entries, err := os.ReadDir(profileConfigDir); err == nil {
		for _, entry := range entries {
			if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".gitconfig") {
				continue
			}
			full := filepath.Join(profileConfigDir, entry.Name())
			if !expectedProfiles[full] {
				r.Add(StatusWarn, "orphan profile config", entry.Name())
			}
		}
	}
	if entries, err := os.ReadDir(credentialsDir); err == nil {
		for _, entry := range entries {
			if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".git-credentials") {
				continue
			}
			full := filepath.Join(credentialsDir, entry.Name())
			if !expectedCreds[full] {
				r.Add(StatusWarn, "orphan credentials file", entry.Name())
				checkOrphanCredentials(r, full)
			}
		}
	}
	_ = homeDir
}

func checkOrphanCredentials(r *Report, path string) {
	info, err := os.Stat(path)
	if err != nil {
		return
	}
	if perm := info.Mode().Perm(); perm&0077 != 0 {
		r.Add(StatusFail, "credentials file permissions", fmt.Sprintf("%s mode %o (want 600)", filepath.Base(path), perm))
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return
	}
	lines := nonEmptyLines(string(data))
	if len(lines) != 1 {
		r.Add(StatusFail, "credentials file format", fmt.Sprintf("%s expected 1 credential line, found %d", filepath.Base(path), len(lines)))
		return
	}
	parsed, err := url.Parse(lines[0])
	if err != nil || parsed.Scheme != "https" || !strings.EqualFold(parsed.Hostname(), "github.com") || parsed.User == nil {
		r.Add(StatusFail, "credentials file format", fmt.Sprintf("%s invalid URL format", filepath.Base(path)))
		return
	}
	if _, hasPassword := parsed.User.Password(); !hasPassword || parsed.User.Username() == "" {
		r.Add(StatusFail, "credentials file format", fmt.Sprintf("%s missing username or PAT", filepath.Base(path)))
	}
}

func checkLegacyFiles(r *Report, homeDir string) {
	if matches, _ := filepath.Glob(filepath.Join(homeDir, ".gitconfig-*")); len(matches) > 0 {
		for _, match := range matches {
			r.Add(StatusWarn, "legacy profile config", filepath.Base(match)+" (migrate with gascli)")
		}
	}
	if matches, _ := filepath.Glob(filepath.Join(homeDir, ".gascli", "credentials-*")); len(matches) > 0 {
		for _, match := range matches {
			r.Add(StatusWarn, "legacy credential file", filepath.Base(match))
		}
	}
	if _, err := os.Stat(filepath.Join(homeDir, ".gascli", "credentials.json")); err == nil {
		r.Add(StatusWarn, "legacy central credentials store", "~/.gascli/credentials.json (migrate with gascli)")
	}
}

func checkGHConfig(r *Report, homeDir string) {
	ghDir := filepath.Join(homeDir, ".config", "gh")
	info, err := os.Stat(ghDir)
	if err != nil {
		if os.IsNotExist(err) {
			r.Add(StatusWarn, "~/.config/gh", "not found (GitHub CLI optional)")
		} else {
			r.Add(StatusFail, "~/.config/gh", err.Error())
		}
		return
	}
	if !info.IsDir() {
		r.Add(StatusFail, "~/.config/gh", "not a directory")
		return
	}

	files := 0
	err = filepath.WalkDir(ghDir, func(path string, d os.DirEntry, walkErr error) error {
		if walkErr != nil {
			r.Add(StatusFail, "~/.config/gh", walkErr.Error())
			return nil
		}
		if d.IsDir() {
			return nil
		}
		files++
		rel, _ := filepath.Rel(ghDir, path)
		display := "~/.config/gh/" + filepath.ToSlash(rel)
		fileInfo, err := d.Info()
		if err != nil {
			r.Add(StatusFail, display, err.Error())
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			r.Add(StatusFail, display, err.Error())
			return nil
		}
		perm := fileInfo.Mode().Perm()
		lowerName := strings.ToLower(d.Name())
		if strings.HasSuffix(lowerName, ".yml") || strings.HasSuffix(lowerName, ".yaml") {
			var parsed any
			if err := yaml.Unmarshal(data, &parsed); err != nil {
				r.Add(StatusFail, display, "invalid YAML: "+err.Error())
				return nil
			}
			if lowerName == "hosts.yml" || lowerName == "hosts.yaml" {
				if perm&0077 != 0 {
					r.Add(StatusFail, display, fmt.Sprintf("insecure permissions %o (want 600)", perm))
					return nil
				}
				r.Add(StatusPass, display, fmt.Sprintf("valid YAML, mode %o", perm))
				return nil
			}
			if perm&0077 != 0 {
				r.Add(StatusWarn, display, fmt.Sprintf("valid YAML, mode %o (recommend 600)", perm))
			} else {
				r.Add(StatusPass, display, fmt.Sprintf("valid YAML, mode %o", perm))
			}
			return nil
		}
		if perm&0077 != 0 {
			r.Add(StatusWarn, display, fmt.Sprintf("readable, mode %o (recommend 600)", perm))
		} else {
			r.Add(StatusPass, display, "readable")
		}
		return nil
	})
	if err != nil {
		r.Add(StatusFail, "~/.config/gh", err.Error())
	}
	if files == 0 {
		r.Add(StatusWarn, "~/.config/gh", "directory contains no files")
	}
}

func gitConfigList(path string) (string, error) {
	cmd := exec.Command("git", "config", "--file", path, "--list")
	out, err := cmd.CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("%v (%s)", err, strings.TrimSpace(string(out)))
	}
	return string(out), nil
}

func gitConfigGet(path, key string) (string, bool) {
	cmd := exec.Command("git", "config", "--file", path, "--get", key)
	out, err := cmd.Output()
	if err != nil {
		return "", false
	}
	return strings.TrimSpace(string(out)), true
}

func gitConfigGetAll(path, key string) []string {
	cmd := exec.Command("git", "config", "--file", path, "--get-all", key)
	out, err := cmd.Output()
	if err != nil {
		return nil
	}
	return nonEmptyLines(string(out))
}

func parseStoreFile(helper string) string {
	if m := quotedFile.FindStringSubmatch(helper); len(m) == 2 {
		return m[1]
	}
	if m := plainFile.FindStringSubmatch(helper); len(m) == 2 {
		return m[1]
	}
	return ""
}

func hasBlankHelperReset(listOut string) bool {
	for _, line := range strings.Split(listOut, "\n") {
		if strings.TrimSpace(line) == "credential.https://github.com.helper=" {
			return true
		}
	}
	return false
}

func scanSecrets(r *Report, label string, data []byte) {
	for i, line := range strings.Split(string(data), "\n") {
		if tokenRegex.MatchString(line) || urlCredsRe.MatchString(line) {
			r.Add(StatusFail, label, fmt.Sprintf("credential/token-like value on line %d", i+1))
		}
	}
}

func secretLines(data []byte) []int {
	var lines []int
	for i, line := range strings.Split(string(data), "\n") {
		if tokenRegex.MatchString(line) || urlCredsRe.MatchString(line) {
			lines = append(lines, i+1)
		}
	}
	return lines
}

func nonEmptyLines(s string) []string {
	var lines []string
	for _, line := range strings.Split(s, "\n") {
		if strings.TrimSpace(line) != "" {
			lines = append(lines, strings.TrimSpace(line))
		}
	}
	return lines
}

func joinInts(nums []int) string {
	parts := make([]string, len(nums))
	for i, n := range nums {
		parts[i] = fmt.Sprintf("%d", n)
	}
	return strings.Join(parts, ", ")
}
