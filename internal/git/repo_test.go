package git

import "testing"

func TestSanitizeRemoteURLRedactsAllUserInfo(t *testing.T) {
	cases := map[string]string{
		"https://ghp_secret@github.com/o/r.git": "https://redacted@github.com/o/r.git",
		"https://user:pass@github.com/o/r.git":  "https://redacted@github.com/o/r.git",
		"https://github.com/o/r.git":            "https://github.com/o/r.git",
		"git@github.com:o/r.git":                "git@github.com:o/r.git",
	}
	for in, want := range cases {
		if got := SanitizeRemoteURL(in); got != want {
			t.Errorf("SanitizeRemoteURL(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestParseGitHubRepo(t *testing.T) {
	valid := []struct {
		url, owner, repo string
	}{
		{"https://github.com/owner/repo", "owner", "repo"},
		{"https://github.com/owner/repo.git", "owner", "repo"},
		{"https://user:pat@github.com/owner/repo.git", "owner", "repo"},
		{"git@github.com:owner/repo.git", "owner", "repo"},
		{"ssh://git@github.com/owner/repo.git", "owner", "repo"},
	}
	for _, tc := range valid {
		owner, repo, err := ParseGitHubRepo(tc.url)
		if err != nil {
			t.Errorf("ParseGitHubRepo(%q) error: %v", tc.url, err)
			continue
		}
		if owner != tc.owner || repo != tc.repo {
			t.Errorf("ParseGitHubRepo(%q) = %q/%q, want %q/%q", tc.url, owner, repo, tc.owner, tc.repo)
		}
	}

	invalid := []string{
		"https://notgithub.com/owner/repo",
		"https://github.com.evil.com/owner/repo",
		"https://evil.com/github.com/owner/repo",
		"https://github.com/onlyowner",
		"git@gitlab.com:owner/repo.git",
		"",
	}
	for _, raw := range invalid {
		if _, _, err := ParseGitHubRepo(raw); err == nil {
			t.Errorf("ParseGitHubRepo(%q) should fail", raw)
		}
	}
}
