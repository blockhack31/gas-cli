# Security

## SSH Key Isolation

### IdentitiesOnly Configuration

SSH config entries use `IdentitiesOnly yes` to prevent GitHub from trying all available keys:

```
Host github.com-work
    HostName github.com
    User git
    IdentityFile ~/.ssh/id_work
    IdentitiesOnly yes
```

This ensures SSH only uses the specified key, avoiding authentication errors when multiple keys are loaded.

### Per-Profile Keys

Convention: `~/.ssh/id_{profile_name}`

```bash
ssh-keygen -t ed25519 -f ~/.ssh/id_work -C "work@company.com"
ssh-keygen -t ed25519 -f ~/.ssh/id_personal -C "personal@example.com"
```

### Platform Integration

- **macOS**: Keys added to Keychain with `ssh-add --apple-use-keychain`
- **Linux**: Standard SSH agent
- **Windows**: Windows SSH agent

## GPG Commit Signing

### Per-Profile Keys

```bash
gpg --full-generate-key
gpg --list-secret-keys --keyid-format LONG
gascli add work "Name" email@example.com YOUR_KEY_ID
```

### Automatic Configuration

Tool sets `user.signingkey` and `commit.gpgsign` per profile.

### Verification

```bash
git log --show-signature
```

## Configuration Storage

- **Non-secret config**: `~/.gascli/config.json` — profile metadata and directory rules; never contains PATs
- **Per-identity profile configs**: `~/.config/git/profiles/<key>.gitconfig` (mode `0600`) — `user` identity, `credential.https://github.com.username`, blank `helper =` reset, and `helper = store --file ...`
- **Per-identity credentials**: `~/.config/git/credentials/<key>.git-credentials` (mode `0600`) — `https://<username>:<PAT>@github.com`
- **Directory binding**: `~/.gitconfig` contains only defaults and `includeIf` lines pointing at profile configs, no secrets
- **Repo-local binding**: scattered repos can set `credential.https://github.com.username` and the `store --file` helper in their local `.git/config` via `gascli gh` / the TUI
- **Exports**: `gascli export` omits PATs by default
- **Legacy migration**: PATs previously stored in `config.json`, `~/.gascli/credentials.json`, or `~/.gascli/credentials-{profile}` are migrated automatically

## Best Practices

1. Use Ed25519 SSH keys (stronger, smaller)
2. Protect private keys with passphrases
3. Rotate keys periodically
4. Use separate keys per profile
5. Enable GPG signing for verified commits
6. Keep credential files at mode `0600`; pay attention to spaces in profile/file paths and quote them
