#!/bin/sh
set -eu

GASCLI_BIN="${1:-$(command -v gascli || true)}"
if [ -z "$GASCLI_BIN" ] || [ ! -x "$GASCLI_BIN" ]; then
  echo "gascli binary not found. Install gascli first or pass its path as an argument." >&2
  exit 1
fi

CONFIG_DIR="${XDG_CONFIG_HOME:-$HOME/.config}/opencode"
CONFIG_FILE="$CONFIG_DIR/opencode.json"
mkdir -p "$CONFIG_DIR"

GASCLI_BIN="$GASCLI_BIN" CONFIG_FILE="$CONFIG_FILE" python3 - <<'PY'
import json, os, shutil, tempfile, time

config_file = os.environ['CONFIG_FILE']
gascli_bin = os.path.abspath(os.path.expanduser(os.environ['GASCLI_BIN']))

data = {}
if os.path.exists(config_file):
    with open(config_file) as f:
        text = f.read().strip()
        if text:
            data = json.loads(text)
    backup = f"{config_file}.bak-{time.strftime('%Y%m%d-%H%M%S')}"
    shutil.copy2(config_file, backup)
    os.chmod(backup, 0o600)

mcp = data.setdefault('mcp', {})
servers = mcp.setdefault('servers', {})
servers['gascli'] = {
    'type': 'local',
    'command': [gascli_bin, 'mcp'],
    'cwd': os.path.expanduser('~'),
    'pool': True,
}

content = json.dumps(data, indent=2) + '\n'
fd, tmp = tempfile.mkstemp(dir=os.path.dirname(config_file), prefix='.opencode-', suffix='.tmp')
try:
    with os.fdopen(fd, 'w') as f:
        f.write(content)
    os.chmod(tmp, 0o600)
    os.replace(tmp, config_file)
finally:
    if os.path.exists(tmp):
        os.unlink(tmp)

print(f"Installed gascli MCP server in {config_file}")
print(f"command: {gascli_bin} mcp")
PY
