// Package mcp implements a Model Context Protocol (MCP) stdio server for gascli.
package mcp

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/calghar/gas-cli/internal/config"
	"github.com/calghar/gas-cli/internal/doctor"
	"github.com/calghar/gas-cli/internal/ghsetup"
	"github.com/calghar/gas-cli/internal/git"
	"github.com/calghar/gas-cli/internal/profile"
)

const (
	defaultProtocolVersion = "2024-11-05"
	serverName             = "gascli"
)

// Server is a stdio MCP server exposing gascli tools.
type Server struct {
	Version string
}

// NewServer creates an MCP server reporting version.
func NewServer(version string) *Server {
	return &Server{Version: version}
}

type rpcRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

type rpcResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type toolDefinition struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	InputSchema map[string]any `json:"inputSchema"`
}

type toolCallParams struct {
	Name      string         `json:"name"`
	Arguments map[string]any `json:"arguments"`
}

type contentItem struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

type toolCallResult struct {
	Content []contentItem `json:"content"`
	IsError bool          `json:"isError,omitempty"`
}

// Serve reads newline-delimited JSON-RPC messages from in and writes responses
// to out until in reaches EOF.
func (s *Server) Serve(in io.Reader, out io.Writer) error {
	reader := bufio.NewReaderSize(in, 1024*1024)
	encoder := json.NewEncoder(out)
	for {
		line, readErr := reader.ReadBytes('\n')
		if trimmed := bytes.TrimSpace(line); len(trimmed) > 0 {
			var req rpcRequest
			if err := json.Unmarshal(trimmed, &req); err != nil {
				resp := rpcResponse{
					JSONRPC: "2.0",
					ID:      json.RawMessage("null"),
					Error:   &rpcError{Code: -32700, Message: "parse error: " + err.Error()},
				}
				if encErr := encoder.Encode(resp); encErr != nil {
					return encErr
				}
			} else {
				resp := s.handleRequest(req)
				if resp != nil {
					if err := encoder.Encode(resp); err != nil {
						return err
					}
				}
			}
		}
		if readErr != nil {
			if readErr == io.EOF {
				return nil
			}
			return readErr
		}
	}
}

func (s *Server) handleRequest(req rpcRequest) *rpcResponse {
	isNotification := len(req.ID) == 0
	if req.Method == "" {
		if isNotification {
			return nil
		}
		return errorResponse(req.ID, -32600, "invalid request: missing method")
	}
	if strings.HasPrefix(req.Method, "notifications/") {
		return nil
	}

	var result any
	var rpcErr *rpcError

	switch req.Method {
	case "initialize":
		result, rpcErr = s.handleInitialize(req.Params)
	case "ping":
		result = map[string]any{}
	case "tools/list":
		result = map[string]any{"tools": tools()}
	case "tools/call":
		result, rpcErr = s.handleToolCall(req.Params)
	case "resources/list":
		result = map[string]any{"resources": []any{}}
	case "prompts/list":
		result = map[string]any{"prompts": []any{}}
	default:
		rpcErr = &rpcError{Code: -32601, Message: "method not found: " + req.Method}
	}

	if isNotification {
		return nil
	}
	if rpcErr != nil {
		return errorResponse(req.ID, rpcErr.Code, rpcErr.Message)
	}
	raw, err := json.Marshal(result)
	if err != nil {
		return errorResponse(req.ID, -32603, err.Error())
	}
	return &rpcResponse{JSONRPC: "2.0", ID: req.ID, Result: raw}
}

func errorResponse(id json.RawMessage, code int, message string) *rpcResponse {
	if len(id) == 0 {
		id = json.RawMessage("null")
	}
	return &rpcResponse{
		JSONRPC: "2.0",
		ID:      id,
		Error:   &rpcError{Code: code, Message: message},
	}
}

func (s *Server) handleInitialize(params json.RawMessage) (any, *rpcError) {
	var p struct {
		ProtocolVersion string `json:"protocolVersion"`
	}
	if len(params) > 0 {
		_ = json.Unmarshal(params, &p)
	}
	version := negotiateProtocolVersion(p.ProtocolVersion)
	return map[string]any{
		"protocolVersion": version,
		"capabilities": map[string]any{
			"tools": map[string]any{"listChanged": false},
		},
		"serverInfo": map[string]any{
			"name":    serverName,
			"version": s.Version,
		},
		"instructions": "Manage GitHub identities, PATs, directory rules, repo credential setup, and configuration health checks with gascli.",
	}, nil
}

func negotiateProtocolVersion(requested string) string {
	switch requested {
	case "2024-11-05", "2025-03-26", "2025-06-18":
		return requested
	default:
		return defaultProtocolVersion
	}
}

func (s *Server) handleToolCall(params json.RawMessage) (any, *rpcError) {
	var p toolCallParams
	if err := json.Unmarshal(params, &p); err != nil {
		return nil, &rpcError{Code: -32602, Message: "invalid params: " + err.Error()}
	}
	if p.Name == "" {
		return nil, &rpcError{Code: -32602, Message: "invalid params: missing tool name"}
	}
	text, isErr := callTool(p.Name, p.Arguments)
	return toolCallResult{
		Content: []contentItem{{Type: "text", Text: text}},
		IsError: isErr,
	}, nil
}

func tools() []toolDefinition {
	stringProp := func(desc string) map[string]any {
		return map[string]any{"type": "string", "description": desc}
	}
	return []toolDefinition{
		{
			Name:        "list_profiles",
			Description: "List configured GitHub profiles (never returns PAT values).",
			InputSchema: schema(nil, nil),
		},
		{
			Name:        "get_current",
			Description: "Show the active gascli profile and current global Git identity configuration.",
			InputSchema: schema(nil, nil),
		},
		{
			Name:        "add_profile",
			Description: "Create or update a GitHub profile. Profile names may contain only letters, numbers, and underscores.",
			InputSchema: schema(map[string]any{
				"name":         stringProp("Profile name (letters, numbers, underscores only)"),
				"git_name":     stringProp("Git user.name"),
				"email":        stringProp("Primary email address"),
				"pat":          stringProp("GitHub Personal Access Token"),
				"gpg_key":      stringProp("GPG signing key ID"),
				"ssh_key_path": stringProp("SSH private key path"),
			}, []string{"name"}),
		},
		{
			Name:        "switch_profile",
			Description: "Switch the global/default Git identity and GitHub credential helper to a profile.",
			InputSchema: schema(map[string]any{
				"profile": stringProp("Profile name"),
				"email":   stringProp("Optional email from the profile's email list to use"),
			}, []string{"profile"}),
		},
		{
			Name:        "set_pat",
			Description: "Set or rotate the GitHub Personal Access Token for a profile. The token is not echoed in the response.",
			InputSchema: schema(map[string]any{
				"profile": stringProp("Profile name"),
				"token":   stringProp("GitHub Personal Access Token"),
			}, []string{"profile", "token"}),
		},
		{
			Name:        "clear_pat",
			Description: "Remove the stored GitHub Personal Access Token for a profile.",
			InputSchema: schema(map[string]any{
				"profile": stringProp("Profile name"),
			}, []string{"profile"}),
		},
		{
			Name:        "add_email",
			Description: "Add an email address to a profile.",
			InputSchema: schema(map[string]any{
				"profile": stringProp("Profile name"),
				"email":   stringProp("Email address to add"),
			}, []string{"profile", "email"}),
		},
		{
			Name:        "remove_email",
			Description: "Remove a non-primary email address from a profile.",
			InputSchema: schema(map[string]any{
				"profile": stringProp("Profile name"),
				"email":   stringProp("Email address to remove"),
			}, []string{"profile", "email"}),
		},
		{
			Name:        "list_emails",
			Description: "List all emails configured for a profile.",
			InputSchema: schema(map[string]any{
				"profile": stringProp("Profile name"),
			}, []string{"profile"}),
		},
		{
			Name:        "list_directory_rules",
			Description: "List directory-to-profile includeIf mappings.",
			InputSchema: schema(nil, nil),
		},
		{
			Name:        "add_directory_rule",
			Description: "Bind a directory tree to a profile using Git includeIf, and configure that profile's Git/SSH files.",
			InputSchema: schema(map[string]any{
				"directory": stringProp("Directory path"),
				"profile":   stringProp("Profile name"),
			}, []string{"directory", "profile"}),
		},
		{
			Name:        "remove_directory_rule",
			Description: "Remove a directory-to-profile rule and its Git includeIf directive.",
			InputSchema: schema(map[string]any{
				"directory": stringProp("Directory path"),
			}, []string{"directory"}),
		},
		{
			Name:        "configure_repo",
			Description: "Configure a Git repository for a profile: set user.name/email, repo-local credential username + store helper, clean HTTPS origin, and verify access.",
			InputSchema: schema(map[string]any{
				"profile": stringProp("Optional profile name; if omitted, match the GitHub owner from origin"),
				"path":    stringProp("Optional repository path; defaults to the MCP server working directory"),
			}, nil),
		},
		{
			Name:        "doctor",
			Description: "Validate ~/.gascli/config.json, ~/.gitconfig, profile configs, credential files, and ~/.config/gh files.",
			InputSchema: schema(nil, nil),
		},
	}
}

func schema(props map[string]any, required []string) map[string]any {
	if props == nil {
		props = map[string]any{}
	}
	out := map[string]any{
		"type":                 "object",
		"properties":           props,
		"additionalProperties": false,
	}
	if len(required) > 0 {
		out["required"] = required
	}
	return out
}

func callTool(name string, args map[string]any) (string, bool) {
	if args == nil {
		args = map[string]any{}
	}
	text, err := dispatchTool(name, args)
	if err != nil {
		return "Error: " + err.Error(), true
	}
	return text, false
}

func dispatchTool(name string, args map[string]any) (string, error) {
	switch name {
	case "list_profiles":
		return toolListProfiles()
	case "get_current":
		return toolGetCurrent()
	case "add_profile":
		return toolAddProfile(args)
	case "switch_profile":
		return toolSwitchProfile(args)
	case "set_pat":
		return toolSetPAT(args, false)
	case "clear_pat":
		return toolSetPAT(args, true)
	case "add_email":
		return toolAddEmail(args)
	case "remove_email":
		return toolRemoveEmail(args)
	case "list_emails":
		return toolListEmails(args)
	case "list_directory_rules":
		return toolListDirectoryRules()
	case "add_directory_rule":
		return toolAddDirectoryRule(args)
	case "remove_directory_rule":
		return toolRemoveDirectoryRule(args)
	case "configure_repo":
		return toolConfigureRepo(args)
	case "doctor":
		return toolDoctor()
	default:
		return "", fmt.Errorf("unknown tool '%s'", name)
	}
}

func loadConfig() (*config.ConfigManager, *config.Config, error) {
	mgr, err := config.NewConfigManager()
	if err != nil {
		return nil, nil, fmt.Errorf("failed to initialize config manager: %w", err)
	}
	cfg, err := mgr.Load()
	if err != nil {
		return nil, nil, fmt.Errorf("failed to load configuration: %w", err)
	}
	return mgr, cfg, nil
}

func stringArg(args map[string]any, key string) string {
	value, _ := args[key].(string)
	return strings.TrimSpace(value)
}

func requireArg(args map[string]any, key string) (string, error) {
	value := stringArg(args, key)
	if value == "" {
		return "", fmt.Errorf("missing required argument '%s'", key)
	}
	return value, nil
}

func jsonText(v any) (string, error) {
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return "", err
	}
	return string(data), nil
}

func toolListProfiles() (string, error) {
	_, cfg, err := loadConfig()
	if err != nil {
		return "", err
	}
	type view struct {
		Name         string   `json:"name"`
		GitName      string   `json:"git_name,omitempty"`
		PrimaryEmail string   `json:"primary_email,omitempty"`
		Emails       []string `json:"emails,omitempty"`
		HasPAT       bool     `json:"has_pat"`
		GPGKey       string   `json:"gpg_key,omitempty"`
		SSHKeyPath   string   `json:"ssh_key_path,omitempty"`
		Current      bool     `json:"current"`
	}
	out := make([]view, 0, len(cfg.Profiles))
	for _, name := range cfg.ProfileNames() {
		p, _ := cfg.GetProfile(name)
		if p == nil {
			continue
		}
		out = append(out, view{
			Name:         p.Name,
			GitName:      p.GitName,
			PrimaryEmail: p.PrimaryEmail,
			Emails:       p.Emails,
			HasPAT:       p.PAT != "",
			GPGKey:       p.GPGKey,
			SSHKeyPath:   p.SSHKeyPath,
			Current:      cfg.CurrentProfile == name,
		})
	}
	return jsonText(map[string]any{"profiles": out})
}

func toolGetCurrent() (string, error) {
	_, cfg, err := loadConfig()
	if err != nil {
		return "", err
	}
	gitMgr, err := git.NewConfigManager()
	if err != nil {
		return "", err
	}
	email, name, signingKey, gpgEnabled := gitMgr.GetCurrentConfig()
	result := map[string]any{
		"active_profile": cfg.CurrentProfile,
		"git": map[string]any{
			"email":       email,
			"name":        name,
			"signing_key": signingKey,
			"gpg_enabled": gpgEnabled,
		},
	}
	return jsonText(result)
}

func toolAddProfile(args map[string]any) (string, error) {
	name, err := requireArg(args, "name")
	if err != nil {
		return "", err
	}
	mgr, cfg, err := loadConfig()
	if err != nil {
		return "", err
	}
	prof := &config.Profile{
		Name:         name,
		GitName:      stringArg(args, "git_name"),
		PrimaryEmail: stringArg(args, "email"),
		GPGKey:       stringArg(args, "gpg_key"),
		SSHKeyPath:   stringArg(args, "ssh_key_path"),
		PAT:          stringArg(args, "pat"),
	}
	if prof.PrimaryEmail != "" {
		prof.Emails = []string{prof.PrimaryEmail}
	}
	if err := profile.Upsert(cfg, prof); err != nil {
		return "", err
	}
	if err := profile.Save(mgr, cfg); err != nil {
		return "", err
	}
	saved, _ := cfg.GetProfile(name)
	var warnings []string
	if saved != nil {
		if err := profile.AfterSave(cfg, saved); err != nil {
			warnings = append(warnings, err.Error())
		}
	}
	return jsonText(map[string]any{
		"message":  fmt.Sprintf("Profile '%s' saved", name),
		"warnings": warnings,
	})
}

func toolSwitchProfile(args map[string]any) (string, error) {
	name, err := requireArg(args, "profile")
	if err != nil {
		return "", err
	}
	mgr, cfg, err := loadConfig()
	if err != nil {
		return "", err
	}
	prof, err := cfg.GetProfile(name)
	if err != nil {
		return "", err
	}
	if prof.PrimaryEmail == "" {
		return "", fmt.Errorf("profile '%s' has no email; add one with add_email first", name)
	}
	emailToUse := prof.PrimaryEmail
	if specific := stringArg(args, "email"); specific != "" {
		found := false
		for _, email := range prof.Emails {
			if email == specific {
				emailToUse = specific
				found = true
				break
			}
		}
		if !found {
			return "", fmt.Errorf("email '%s' not found in profile '%s'", specific, name)
		}
	}
	gitMgr, err := git.NewConfigManager()
	if err != nil {
		return "", err
	}
	switchProfile := *prof
	switchProfile.PrimaryEmail = emailToUse
	if err := gitMgr.SwitchProfile(&switchProfile); err != nil {
		return "", fmt.Errorf("failed to switch Git configuration: %w", err)
	}
	cfg.CurrentProfile = name
	if err := mgr.Save(cfg); err != nil {
		return "", err
	}
	return jsonText(map[string]any{
		"message": fmt.Sprintf("Switched to profile '%s'", name),
		"profile": name,
		"email":   emailToUse,
		"name":    prof.GitName,
	})
}

func toolSetPAT(args map[string]any, clear bool) (string, error) {
	name, err := requireArg(args, "profile")
	if err != nil {
		return "", err
	}
	mgr, cfg, err := loadConfig()
	if err != nil {
		return "", err
	}
	prof, err := cfg.GetProfile(name)
	if err != nil {
		return "", err
	}
	if clear {
		prof.PAT = ""
	} else {
		token, err := requireArg(args, "token")
		if err != nil {
			return "", err
		}
		prof.PAT = token
	}
	if err := cfg.AddProfile(prof); err != nil {
		return "", err
	}
	if err := mgr.Save(cfg); err != nil {
		return "", err
	}
	if gitMgr, err := git.NewConfigManager(); err == nil {
		_ = gitMgr.SetupAllProfiles(cfg)
	}
	action := "PAT set"
	if clear {
		action = "PAT cleared"
	}
	return jsonText(map[string]any{
		"message": fmt.Sprintf("%s for profile '%s'", action, name),
		"profile": name,
		"has_pat": prof.PAT != "",
	})
}

func toolAddEmail(args map[string]any) (string, error) {
	name, err := requireArg(args, "profile")
	if err != nil {
		return "", err
	}
	email, err := requireArg(args, "email")
	if err != nil {
		return "", err
	}
	mgr, cfg, err := loadConfig()
	if err != nil {
		return "", err
	}
	if err := cfg.AddEmail(name, email); err != nil {
		return "", err
	}
	if err := mgr.Save(cfg); err != nil {
		return "", err
	}
	if gitMgr, err := git.NewConfigManager(); err == nil {
		_ = gitMgr.SetupAllProfiles(cfg)
	}
	return jsonText(map[string]any{"message": fmt.Sprintf("Added email '%s' to profile '%s'", email, name)})
}

func toolRemoveEmail(args map[string]any) (string, error) {
	name, err := requireArg(args, "profile")
	if err != nil {
		return "", err
	}
	email, err := requireArg(args, "email")
	if err != nil {
		return "", err
	}
	mgr, cfg, err := loadConfig()
	if err != nil {
		return "", err
	}
	if err := cfg.RemoveEmail(name, email); err != nil {
		return "", err
	}
	if err := mgr.Save(cfg); err != nil {
		return "", err
	}
	if gitMgr, err := git.NewConfigManager(); err == nil {
		_ = gitMgr.SetupAllProfiles(cfg)
	}
	return jsonText(map[string]any{"message": fmt.Sprintf("Removed email '%s' from profile '%s'", email, name)})
}

func toolListEmails(args map[string]any) (string, error) {
	name, err := requireArg(args, "profile")
	if err != nil {
		return "", err
	}
	_, cfg, err := loadConfig()
	if err != nil {
		return "", err
	}
	prof, err := cfg.GetProfile(name)
	if err != nil {
		return "", err
	}
	return jsonText(map[string]any{
		"profile":       name,
		"primary_email": prof.PrimaryEmail,
		"emails":        prof.Emails,
	})
}

func toolListDirectoryRules() (string, error) {
	_, cfg, err := loadConfig()
	if err != nil {
		return "", err
	}
	return jsonText(map[string]any{"directory_rules": cfg.DirectoryRules})
}

func toolAddDirectoryRule(args map[string]any) (string, error) {
	directory, err := requireArg(args, "directory")
	if err != nil {
		return "", err
	}
	profileName, err := requireArg(args, "profile")
	if err != nil {
		return "", err
	}
	info, err := os.Stat(directory)
	if err != nil {
		if os.IsNotExist(err) {
			return "", fmt.Errorf("directory does not exist: %s", directory)
		}
		return "", fmt.Errorf("failed to check directory: %w", err)
	}
	if !info.IsDir() {
		return "", fmt.Errorf("path is not a directory: %s", directory)
	}
	mgr, cfg, err := loadConfig()
	if err != nil {
		return "", err
	}
	prof, err := cfg.GetProfile(profileName)
	if err != nil {
		return "", err
	}
	if err := cfg.AddDirectoryRule(directory, profileName); err != nil {
		return "", err
	}
	if err := mgr.Save(cfg); err != nil {
		return "", err
	}
	gitMgr, err := git.NewConfigManager()
	if err != nil {
		return "", err
	}
	if err := gitMgr.SetupProfile(prof, directory); err != nil {
		return "", fmt.Errorf("failed to setup Git includeIf: %w", err)
	}
	return jsonText(map[string]any{
		"message":   fmt.Sprintf("Directory rule added: %s -> %s", directory, profileName),
		"directory": directory,
		"profile":   profileName,
	})
}

func toolRemoveDirectoryRule(args map[string]any) (string, error) {
	directory, err := requireArg(args, "directory")
	if err != nil {
		return "", err
	}
	mgr, cfg, err := loadConfig()
	if err != nil {
		return "", err
	}
	if err := cfg.RemoveDirectoryRule(directory); err != nil {
		return "", err
	}
	if err := mgr.Save(cfg); err != nil {
		return "", err
	}
	gitMgr, err := git.NewConfigManager()
	if err != nil {
		return "", err
	}
	if err := gitMgr.RemoveIncludeIf(directory); err != nil {
		return "", err
	}
	return jsonText(map[string]any{"message": fmt.Sprintf("Directory rule removed: %s", directory), "directory": directory})
}

func toolConfigureRepo(args map[string]any) (string, error) {
	mgr, cfg, err := loadConfig()
	if err != nil {
		return "", err
	}
	if repoPath := stringArg(args, "path"); repoPath != "" {
		absPath, err := filepath.Abs(repoPath)
		if err != nil {
			return "", fmt.Errorf("failed to resolve repository path: %w", err)
		}
		info, err := os.Stat(absPath)
		if err != nil {
			return "", fmt.Errorf("failed to check repository path: %w", err)
		}
		if !info.IsDir() {
			return "", fmt.Errorf("repository path is not a directory: %s", absPath)
		}
		oldDir, err := os.Getwd()
		if err != nil {
			return "", fmt.Errorf("failed to get current directory: %w", err)
		}
		if err := os.Chdir(absPath); err != nil {
			return "", fmt.Errorf("failed to switch to repository path: %w", err)
		}
		defer func() { _ = os.Chdir(oldDir) }()
	}
	profileName := stringArg(args, "profile")
	if profileName == "" {
		repoInfo, err := git.GetGitHubRepoInfo()
		if err != nil {
			_, msg := ghsetup.UserFacingError(err)
			return "", fmt.Errorf("%s", msg)
		}
		owner, _, err := git.ParseGitHubRepo(repoInfo.URL)
		if err != nil {
			return "", err
		}
		resolved, _ := ghsetup.FindProfile(cfg, owner)
		if resolved == "" {
			return "", fmt.Errorf("no matching profile for GitHub owner '%s'; pass 'profile' explicitly", owner)
		}
		profileName = resolved
	}
	result, err := ghsetup.ConfigureRepoWithProfile(cfg, profileName)
	if err != nil {
		return "", err
	}
	if err := profile.Save(mgr, cfg); err != nil {
		return "", err
	}
	return jsonText(result)
}

func toolDoctor() (string, error) {
	report, err := doctor.Run()
	if err != nil {
		return "", err
	}
	var buf strings.Builder
	report.Render(&buf)
	return buf.String(), nil
}
