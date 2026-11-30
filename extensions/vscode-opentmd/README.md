# OpenTMD VS Code Extension

VS Code integration for the OpenTMD daemon: chat, code actions, session history, LSP/MCP views.

## Setup

1. Build and install CLI: `./scripts/build.sh && ./scripts/install.sh`
2. Compile extension: `cd extensions/vscode-opentmd && npm install && npm run compile`
3. Press F5 in VS Code to launch Extension Development Host

## Package & install

One-click: `./scripts/build-vscode.sh` (`--no-install` to only package, `--cli` to also build the CLI).

Manual:

```bash
cd extensions/vscode-opentmd && npm install && npm run package   # → dist/opentmd-vscode.vsix
code --install-extension dist/opentmd-vscode.vsix --force
```

Then run **Developer: Reload Window**.

## Usage

- **OpenTMD: Start Daemon** — starts `opentmd daemon --port 13456`
- **OpenTMD: Open Chat** — sidebar chat (`Ctrl+Alt+O`) connected to daemon SSE `/chat`: Markdown code blocks with copy / insert-at-cursor / open-as-new-file, **Stop** button (`Esc`), `↑` input history, history replay on reload
- **Tool cards** (Copilot Chat / Cursor style) — each tool call is a collapsible card with kind icon, target (click a file path to open it), live spinner → ✓/✗ with duration, arguments, output, and an inline diff for `edit_file`; consecutive calls stay grouped under the same assistant turn
- **Inline approvals** — permission requests appear as an in-chat card (允许一次 / 本会话允许 / 拒绝); falls back to a modal when the view is hidden
- **Editor context chip** — current file / selection is attached to each message (click the 📎 chip to toggle)
- **OpenTMD: Switch Session** — pick a past session (`GET /sessions`) and replay its transcript
- **Editor context menu → OpenTMD** — Explain (`Ctrl+Alt+E`) / Fix (`Ctrl+Alt+F`) / Refactor / Generate Tests for the selection; **Ask About Selection** only prefills the input
- **OpenTMD: Ask About File** — Explorer / editor-tab context menu
- **OpenTMD: Fix Problems in Current File** — sends the file's diagnostics to the agent
- **OpenTMD: Open Web UI** — opens the daemon's built-in web UI
- **Status bar** — daemon state and model; click to start the daemon / open chat
- Daemon is auto-started on first message (`opentmd.autoStartDaemon`)
- **LSP sidebar** — tree view showing language server status (running / idle / missing)
- **MCP sidebar** — tree view showing MCP server connection status
- **Chat LSP events** — SSE `lsp_connect` events shown in chat panel during tool runs
- **OpenTMD: Reload Config** — `POST /config/reload` hot-reload from `~/.opentmd/config.toml`
- **OpenTMD: Reload LSP** — restart LSP clients via daemon

## Configuration

| Setting | Default | Description |
|---------|---------|-------------|
| `opentmd.daemonPort` | 13456 | Daemon HTTP port |
| `opentmd.binaryPath` | opentmd | Path to CLI binary |
| `opentmd.autoStartDaemon` | true | Auto-start daemon when sending a message |

## Daemon endpoints used

| Endpoint | Purpose |
|----------|---------|
| `GET /health` | Check daemon is running |
| `POST /chat` | SSE chat (`text`, `tool_start`, `tool_call`, `tool_result`, `permission_request`, `lsp_connect`, `done`) |
| `GET /sessions` | Session history / switch |
| `POST /sessions/new` | New session |
| `POST /permission/respond` | Tool approval |
| `GET /config` | Model shown in status bar |
| `GET /lsp/status` | LSP tree view |
| `POST /lsp/reload` | Restart LSP |
| `GET /mcp/status` | MCP tree view |
| `POST /mcp/reload` | Reload MCP |
| `POST /config/reload` | Reload config.toml |
