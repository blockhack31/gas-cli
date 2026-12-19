# Command Reference

## MCP Server

```bash
gascli mcp
```

Starts a Model Context Protocol stdio server for AI clients. Exposes tools for listing/adding/switching profiles, managing PATs and emails, directory rules, repo configuration, and diagnostics. All responses stay on stdout as newline-delimited JSON-RPC; PAT values are never returned.

Example client configuration:

```json
{
  "mcpServers": {
    "gascli": { "command": "/usr/local/bin/gascli", "args": ["mcp"] }
  }
}
```

## Diagnostics

```bash
gascli doctor   # aliases: gascli check, gascli validate
```

Validates `~/.gascli/config.json`, `~/.gitconfig` and its `includeIf` targets, `~/.config/git/profiles/*.gitconfig`, `~/.config/git/credentials/*.git-credentials`, and `~/.config/gh/*` files (YAML syntax and permissions). Exits non-zero if any check fails.

## Profile Management

```bash
gascli add <name> [git-name] [email|pat] [gpg-key] [--pat TOKEN]
gascli list | gascli ls
gascli current
gascli remove <name>
```

Name is required; git-name, email, and gpg-key are optional. Tokens starting with `ghp_` are auto-detected as PAT: `gascli add work ghp_xxx` or `gascli add work "John Doe" ghp_xxx`. Add email later with `add-email`.

## PAT (Personal Access Token)

```bash
gascli pat set <profile> <token>
gascli pat clear <profile>
```

For HTTPS authentication. Each profile gets its own 0600 git-credential-store file at `~/.config/git/credentials/<key>.git-credentials` (containing `https://<username>:<PAT>@github.com`) and a matching profile config at `~/.config/git/profiles/<key>.gitconfig` with `credential.username`, a blank `helper =` reset, and `helper = store --file ...`. PATs are not written into `config.json`, `.gitconfig`, or remote URLs. Profile names may contain only letters, numbers, and underscores (no spaces).

## Directory-Based Switching (Git includeIf)

```bash
# Primary workflow - set up once, automatic thereafter
gascli auto <directory> <profile>
gascli auto-list
gascli auto-remove <directory>
```

Creates `.gitconfig-{profile}` files and adds `includeIf` directives. Git automatically loads the correct config based on repository location.

## Manual Switching

```bash
gascli switch <profile> [email]
gascli --auto-ssh switch <profile>  # Also adds SSH key to keychain
```

Modifies global git config. Use `auto` for directory-based switching instead.

## Email Management

```bash
gascli add-email <profile> <email>
gascli remove-email <profile> <email>
gascli list-emails <profile>
```

## Import/Export

```bash
gascli export [file]     # Prints to stdout if no file; PATs are not included
gascli import <file>
```

## Repo Setup (gh)

```bash
gascli gh
```

Scans `.git/config` for remote origin URL, extracts GitHub username, finds matching profile (by git-name), and configures:
- `git config user.name` (GitHub username)
- `git config user.email` (profile primary email)
- `git remote set-url origin https://github.com/OWNER/REPO.git` with repo-local `credential.username` and `git-credential-store` helper backed by the profile's 0600 credentials file

If no profile matches the GitHub username, lists profiles and prompts for selection. Run from repo root.

## Global Flags

- `--auto-ssh, -s`: Add SSH key to platform keychain
- `--yes, -y`: Skip confirmations
- `--help, -h`: Command help
- `--version, -v`: Show version

## SSH Configuration

Automatically creates entries in `~/.ssh/config`:

```
Host github.com-{profile}
    HostName github.com
    User git
    IdentityFile ~/.ssh/id_{profile}
    IdentitiesOnly yes
```

Use in git URLs: `git@github.com-work:user/repo.git`
