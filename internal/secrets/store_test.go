package secrets

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestStorePerProfileFiles(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "credentials")
	store := NewStoreAt(dir)

	if err := store.Set("work", "work", "ghp_first"); err != nil {
		t.Fatalf("Set failed: %v", err)
	}
	if err := store.Set("personal account", "Personal-Account", "ghp_second"); err != nil {
		t.Fatalf("Set failed: %v", err)
	}

	got, err := store.Get("work")
	if err != nil || got != "ghp_first" {
		t.Fatalf("Get work = %q, %v; want ghp_first", got, err)
	}
	got, err = store.Get("personal account")
	if err != nil || got != "ghp_second" {
		t.Fatalf("Get personal = %q, %v; want ghp_second", got, err)
	}

	info, err := os.Stat(store.Path("work"))
	if err != nil {
		t.Fatalf("stat credentials file: %v", err)
	}
	if perm := info.Mode().Perm(); perm != 0600 {
		t.Fatalf("credentials permissions = %o, want 600", perm)
	}
	data, err := os.ReadFile(store.Path("work"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(string(data), "https://work:ghp_first@github.com") {
		t.Fatalf("unexpected credential file content: %q", string(data))
	}
	if strings.Contains(store.Path("personal account"), " ") {
		t.Fatalf("credential filename must not contain spaces: %q", store.Path("personal account"))
	}

	if err := store.Delete("work"); err != nil {
		t.Fatalf("Delete failed: %v", err)
	}
	got, err = store.Get("work")
	if err != nil || got != "" {
		t.Fatalf("Get deleted = %q, %v; want empty", got, err)
	}
	if _, err := os.Stat(store.Path("work")); !os.IsNotExist(err) {
		t.Fatalf("credentials file should be removed, stat err=%v", err)
	}
}

func TestStoreReplaceAllUpdatesEntriesAndRemovesStaleFiles(t *testing.T) {
	store := NewStoreAt(filepath.Join(t.TempDir(), "credentials"))
	if err := store.ReplaceAll(map[string]Entry{
		"a": {Username: "alice", Token: "1"},
		"b": {Username: "bob", Token: ""},
		"c": {Username: "carol", Token: "3"},
	}); err != nil {
		t.Fatalf("ReplaceAll failed: %v", err)
	}
	for profile, want := range map[string]string{"a": "1", "c": "3"} {
		got, err := store.Get(profile)
		if err != nil || got != want {
			t.Fatalf("Get(%q) = %q, %v; want %q", profile, got, err, want)
		}
	}

	// Change the username for profile a and the token for c.
	if err := store.ReplaceAll(map[string]Entry{
		"a": {Username: "alice-renamed", Token: "1"},
		"c": {Username: "carol", Token: "4"},
	}); err != nil {
		t.Fatalf("replace update failed: %v", err)
	}
	data, _ := os.ReadFile(store.Path("a"))
	if !strings.Contains(string(data), "https://alice-renamed:1@github.com") {
		t.Fatalf("username update not written: %q", string(data))
	}
	if got, _ := store.Get("c"); got != "4" {
		t.Fatalf("token update not written: %q", got)
	}

	if err := store.ReplaceAll(map[string]Entry{
		"a": {Username: "alice-renamed", Token: "1"},
	}); err != nil {
		t.Fatalf("second ReplaceAll failed: %v", err)
	}
	if _, err := os.Stat(store.Path("c")); !os.IsNotExist(err) {
		t.Fatalf("stale c credentials file should be removed, stat err=%v", err)
	}
	if _, err := os.Stat(store.Path("a")); err != nil {
		t.Fatalf("a credentials file should remain: %v", err)
	}
}

func TestFileKeyAndUsername(t *testing.T) {
	if FileKey("AI worker") == FileKey("ai worker") {
		t.Fatal("FileKey must avoid case-insensitive collisions")
	}
	if strings.ContainsAny(FileKey("AI worker"), " ") {
		t.Fatalf("FileKey contains space: %q", FileKey("AI worker"))
	}
	if got := SanitizeUsername("AI worker"); got != "AI-worker" {
		t.Fatalf("SanitizeUsername = %q, want AI-worker", got)
	}
	if got := SanitizeUsername("uonce09@gmail.com"); got != "uonce09-gmail.com" {
		t.Fatalf("SanitizeUsername = %q, want uonce09-gmail.com", got)
	}
}
