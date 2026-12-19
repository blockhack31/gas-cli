---
name: gascli-mcp
description: Install, configure, and use the gascli MCP (Model Context Protocol) server for managing GitHub identities, PATs, git-credential-store files, includeIf directory rules, repo HTTPS setup, and config validation. Use when working with gascli MCP, multiple GitHub accounts, Git credentials, or checking ~/.gitconfig and ~/.config/gh files.
---

# gascli MCP Skill

## Install / Configure the MCP Server

The MCP server is exposed by the `gascli` binary over stdio:

```bash
gascli mcp
```

Install it into an MCP-capable client using an absolute binary path.

### OpenCode

```json
{
  "mcp": {
    "servers": {
      "gascli": {
        "type": "local",
        "command": ["/usr/local/bin/gascli", "mcp"],
        "cwd": "/Users/hesdx",
        "pool": true
      }
    }
  }
}
```

Or run the installer from this skill folder:

```bash
./install.sh
```

### Generic MCP client

```json
{
  "mcpServers": {
    "gascli": {
      "command": "/usr/local/bin/gascli",
      "args": ["mcp"]
    }
  }
}
```

### Verify the MCP server

```bash
gascli --version
gascli doctor
printf '%s\n' \
  '{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2024-11-05"}}' \
  '{"jsonrpc":"2.0","id":2,"method":"tools/list"}' \
| gascli mcp
```

The second response lists 14 tools and the server info reports `gascli` and its version.

## Available MCP Tools

| Tool | Purpose |
|------|---------|
| `list_profiles` | List profiles (never returns PAT values) |
| `get_current` | Show active profile and global Git identity |
| `add_profile` | Create/update a profile (letters, numbers, underscores only) |
| `switch_profile` | Set global/default Git identity + GitHub credential helper |
| `set_pat` / `clear_pat` | Store/remove a profile PAT (token is not echoed) |
| `add_email` / `remove_email` / `list_emails` | Manage profile emails |
| `list_directory_rules` / `add_directory_rule` / `remove_directory_rule` | Manage includeIf directory mappings |
| `configure_repo` | Configure a repo (`path` optional, defaults to server cwd): user.name/email, repo-local credential username + store helper, clean HTTPS origin, verify access |
| `doctor` | Validate `~/.gascli/config.json`, `~/.gitconfig`, profile configs, `.git-credentials`, and `~/.config/gh` files |

## Storage Layout

- Non-secret config: `~/.gascli/config.json` (no PATs)
- Profile configs: `~/.config/git/profiles/<key>.gitconfig` (mode 0600)
- Credentials: `~/.config/git/credentials/<key>.git-credentials` (mode 0600, `https://<username>:<PAT>@github.com`)
- Global Git config: `~/.gitconfig` with defaults and `includeIf` lines only, no tokens
- GitHub CLI config checked by doctor: `~/.config/gh/config.yml`, `~/.config/gh/hosts.yml`

## Usage Guidance

- Prefer MCP tools over shell commands when they are available.
- Never echo or print PAT values; `set_pat` accepts the token but tool responses omit it.
- For `git clone` in an arbitrary folder, use `switch_profile` to select the default identity first; `includeIf` directory rules only apply inside bound directories.
- After changing profile or PAT data, run `doctor` to verify syntax, permissions, and consistency.
- To bind directories, add `add_directory_rule` with the directory path and profile name; use `list_directory_rules` to review.
