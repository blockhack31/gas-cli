---
name: gas-cli
description: Develop and extend gas-cli (GitHub Account Switcher CLI). Use when contributing to gas-cli, adding features, fixing bugs, or answering questions about multi-profile Git/SSH/GPG management, includeIf automation, or PAT authentication.
---

# gas-cli Agent Skill

## What gas-cli Does

gas-cli manages multiple GitHub identities with automatic directory-based switching via Git's `includeIf`, SSH key isolation, GPG signing, and PAT for HTTPS.

## Key Paths

| Path | Purpose |
|------|---------|
| `~/.gascli/config.json` | Profiles, directory rules (no PATs) |
| `~/.config/git/profiles/<key>.gitconfig` | Per-identity Git config with `credential.username`, blank `helper =` reset, and `store --file` helper (0600) |
| `~/.config/git/credentials/<key>.git-credentials` | Per-identity `git-credential-store` file: `https://<user>:<PAT>@github.com` (0600) |
| `~/.gitconfig` | Defaults and `includeIf` lines only, no secrets |
| `~/.config/gh/hosts.yml`, `config.yml` | GitHub CLI config checked by `gascli doctor` |
| `~/.ssh/config` | Host aliases `github.com-<profile>` |
| `~/.ssh/id_<profile>` | SSH keys (user-created) |

## Architecture

```
cmd/          # Cobra commands (add, list, switch, auto, pat, doctor, mcp, etc.)
internal/
  config/     # Profile struct, ConfigManager, Load/Save, legacy PAT migration
  secrets/    # Per-identity 0600 git-credential-store files
  git/        # SetupProfile, credential.username + store helper, includeIf, doctor checks
  ssh/        # SSH config entries, GetSSHKeyPath
  doctor/     # Config validation for gitconfig, credentials, ~/.config/gh
  mcp/        # MCP stdio server exposing gascli tools
  tui/        # Bubble Tea interactive UI
  platform/   # Keychain: Darwin, Linux, Windows
```

**Profile struct** (`internal/config/profile.go`): `Name`, `Emails`, `PrimaryEmail`, `GitName`, `GPGKey`, `SSHKeyPath`, `PAT` (runtime only, from per-identity credentials file)

**Profile names** must match `^[A-Za-z0-9_]+$` (letters, numbers, underscores only).

## Command Reference

```bash
# Profiles (name required; git-name, email|pat optional)
gascli add <name> [git-name] [email|pat] [gpg-key] [--pat TOKEN]
# name + git-name + PAT: gascli add work "John Doe" ghp_xxx
gascli list | gascli ls
gascli remove <name>

# Directory-based (includeIf)
gascli auto <directory> <profile>
gascli auto-list
gascli auto-remove <directory>

# Manual switch
gascli switch <profile> [email]
gascli --auto-ssh switch <profile>

# Repo setup (from .git/config)
gascli gh   # Parse remote URL, match profile by git-name, set user.name/email/remote

# PAT
gascli pat set <profile> <token>
gascli pat clear <profile>

# Emails
gascli add-email <profile> <email>
gascli remove-email <profile> <email>
gascli list-emails <profile>

# Backup
gascli export [file]     # PATs are not included
gascli import <file>

# Diagnostics / MCP
gascli doctor            # aliases: check, validate
gascli mcp               # MCP stdio server
```

## Adding Features

1. **New profile field**: Add to `Profile` in `internal/config/profile.go`, update `Validate()` if needed.
2. **New command**: Create `cmd/foo.go`, register in `init()` with `rootCmd.AddCommand()`.
3. **Git integration**: Extend `internal/git/config.go` `SetupProfile()` for profile-specific gitconfig.
4. **PAT/credential**: PATs sync via `ConfigManager.Save` into per-identity `~/.config/git/credentials/<key>.git-credentials` files with mode `0600`; usernames derive from `GitName` (fallback profile name). Profile gitconfig uses `credential.username`, blank `helper =`, and `helper = store --file ...`.
5. **MCP tools**: Add to `internal/mcp/server.go` tools list and switch dispatch.

## Conventions

- SSH key path: `~/.ssh/id_<profileName>`
- Host alias: `github.com-<profileName>`
- Build output: `./bin/gascli`; install: `/usr/local/bin` or `$GOPATH/bin`
- Run `gascli doctor` after config/credential changes
- See `.cursor/skills/gascli-mcp/SKILL.md` for MCP install/config/use

## Additional Resources

- [docs/commands.md](../../../docs/commands.md) - Full command reference
- [docs/security.md](../../../docs/security.md) - SSH, GPG, storage
- [docs/user-guide.md](../../../docs/user-guide.md) - Workflows
