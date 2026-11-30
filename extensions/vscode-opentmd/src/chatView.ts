import * as vscode from 'vscode';
import * as crypto from 'crypto';
import * as path from 'path';
import { DaemonClient, SessionSummary, daemonPort, ensureDaemon } from './daemonClient';

type Decision = 'allow_once' | 'allow_session' | 'deny';

export class ChatViewProvider implements vscode.WebviewViewProvider {
  public static readonly viewType = 'opentmd.chatView';
  private sessionId?: string;
  private view?: vscode.WebviewView;
  private abort?: AbortController;
  private ready = false;
  private pending: unknown[] = [];
  private approvals = new Map<string, (d: Decision) => void>();
  private contextOn: boolean;
  readonly onSessionChange = new vscode.EventEmitter<string | undefined>();

  constructor(private readonly ext: vscode.ExtensionContext) {
    this.sessionId = ext.globalState.get<string>('sessionId');
    this.contextOn = ext.globalState.get<boolean>('includeContext', true);
    const refresh = (): void => this.postContext();
    ext.subscriptions.push(
      vscode.window.onDidChangeActiveTextEditor(refresh),
      vscode.window.onDidChangeTextEditorSelection(refresh),
    );
  }

  private editorContext(): { label: string; title: string; text: string } | undefined {
    const editor = vscode.window.activeTextEditor;
    if (!editor || editor.document.uri.scheme === 'output') return undefined;
    const doc = editor.document;
    const file = vscode.workspace.asRelativePath(doc.uri);
    const sel = editor.selection;
    if (sel.isEmpty) {
      return { label: `📎 ${file}`, title: '当前文件将作为上下文发送', text: `[当前文件: ${file}]` };
    }
    const range = `${sel.start.line + 1}-${sel.end.line + 1}`;
    const code = doc.getText(sel).slice(0, 4000);
    return {
      label: `📎 ${file}:${range}`,
      title: '当前文件与选中代码将作为上下文发送',
      text: `[当前文件: ${file}，选中行 ${range}]\n\`\`\`${doc.languageId}\n${code}\n\`\`\``,
    };
  }

  private postContext(): void {
    const c = this.editorContext();
    this.post({
      type: 'context',
      label: c ? c.label : '📎 无打开的文件',
      title: (c?.title ?? '') + '（点击切换）',
      on: this.contextOn && !!c,
    });
  }

  get busy(): boolean {
    return !!this.abort;
  }

  resolveWebviewView(webviewView: vscode.WebviewView): void {
    this.view = webviewView;
    this.ready = false;
    webviewView.onDidDispose(() => { this.view = undefined; this.ready = false; });
    const mediaRoot = vscode.Uri.joinPath(this.ext.extensionUri, 'media');
    webviewView.webview.options = { enableScripts: true, localResourceRoots: [mediaRoot] };
    webviewView.webview.html = this.html(webviewView.webview, mediaRoot);

    webviewView.webview.onDidReceiveMessage(async (msg) => {
      switch (msg.type) {
        case 'ready':
          this.ready = true;
          this.post({ type: 'session', id: this.sessionId?.slice(0, 8) ?? '—' });
          this.postContext();
          await this.replay();
          for (const m of this.pending.splice(0)) this.post(m);
          break;
        case 'chat': await this.chat(String(msg.text ?? '')); break;
        case 'stop': this.stop(); break;
        case 'toggle_context':
          this.contextOn = !this.contextOn;
          await this.ext.globalState.update('includeContext', this.contextOn);
          this.postContext();
          break;
        case 'permission': {
          const done = this.approvals.get(String(msg.id));
          this.approvals.delete(String(msg.id));
          done?.(msg.decision as Decision);
          break;
        }
        case 'open_file': await this.openFile(String(msg.path ?? ''), Number(msg.line) || undefined); break;
        case 'new_session': await this.newSession(); break;
        case 'pick_session': await this.pickSession(); break;
        case 'copy':
          await vscode.env.clipboard.writeText(String(msg.text ?? ''));
          vscode.window.setStatusBarMessage('OpenTMD: 已复制代码', 2000);
          break;
        case 'insert': await this.insertCode(String(msg.text ?? '')); break;
        case 'newfile': {
          const doc = await vscode.workspace.openTextDocument({
            content: String(msg.text ?? ''),
            language: msg.lang || undefined,
          });
          await vscode.window.showTextDocument(doc);
          break;
        }
      }
    });
  }

  private post(m: unknown): void {
    this.view?.webview.postMessage(m);
  }

  private async insertCode(code: string): Promise<void> {
    const editor = vscode.window.activeTextEditor ?? vscode.window.visibleTextEditors[0];
    if (!editor) {
      vscode.window.showWarningMessage('没有可插入的活动编辑器');
      return;
    }
    await editor.edit((b) => {
      if (editor.selection.isEmpty) b.insert(editor.selection.active, code);
      else b.replace(editor.selection, code);
    });
  }

  stop(): void {
    this.abort?.abort();
    for (const done of this.approvals.values()) done('deny');
    this.approvals.clear();
  }

  private async openFile(p: string, line?: number): Promise<void> {
    if (!p) return;
    const root = vscode.workspace.workspaceFolders?.[0]?.uri;
    const uri = path.isAbsolute(p) ? vscode.Uri.file(p) : root ? vscode.Uri.joinPath(root, p) : undefined;
    if (!uri) return;
    try {
      const doc = await vscode.workspace.openTextDocument(uri);
      const pos = new vscode.Position(Math.max(0, (line ?? 1) - 1), 0);
      await vscode.window.showTextDocument(doc, { selection: new vscode.Range(pos, pos), preview: true });
    } catch {
      vscode.window.showWarningMessage(`无法打开 ${p}`);
    }
  }

  private async replay(): Promise<void> {
    if (!this.sessionId) return;
    try {
      const client = new DaemonClient(daemonPort());
      if (!(await client.health())) return;
      const found = (await client.listSessions()).find((s) => s.id === this.sessionId);
      this.sendReplay(found);
    } catch {
      /* history replay is best-effort */
    }
  }

  private sendReplay(s?: SessionSummary): void {
    const turns = (s?.messages ?? [])
      .filter((m) => (m.role === 'user' || m.role === 'assistant') && m.content && !m.summary)
      .map((m) => ({ role: m.role, text: m.content }));
    if (turns.length) this.post({ type: 'replay', turns });
  }

  async chat(text: string): Promise<void> {
    if (!text.trim() || this.abort) return;
    const cfg = vscode.workspace.getConfiguration('opentmd');
    const port = cfg.get<number>('daemonPort', 13456);
    const workDir = vscode.workspace.workspaceFolders?.[0]?.uri.fsPath;
    const client = new DaemonClient(port);

    if (!(await ensureDaemon(client, port, workDir))) {
      this.post({ type: 'error', text: 'Daemon 未运行，请执行 OpenTMD: Start Daemon' });
      return;
    }

    const ctx = this.contextOn ? this.editorContext() : undefined;
    const message = ctx ? `${ctx.text}\n\n${text}` : text;

    const ac = new AbortController();
    this.abort = ac;
    try {
      const result = await client.chat(
        message,
        async (event, data) => {
          if (event === 'text' && data.content) this.post({ type: 'delta', text: data.content });
          if (event === 'tool_start' && data.status) this.post({ type: 'status', text: data.status });
          if (event === 'tool_call') this.post({ type: 'tool_call', ...data });
          if (event === 'tool_result') this.post({ type: 'tool_result', ...data });
          if (event === 'lsp_connect') {
            const line = data.status === 'started'
              ? `✓ LSP ${data.command} started (.${data.ext})`
              : `× LSP ${data.command} failed (.${data.ext}): ${data.error ?? ''}`;
            this.post({ type: 'lsp', text: line });
          }
          if (event === 'permission_request') await this.handlePermission(client, data);
          if (event === 'error' && data.message) this.post({ type: 'error', text: data.message });
          if (event === 'done') this.post({ type: 'done', stopReason: data.stop_reason || 'complete' });
        },
        { sessionId: this.sessionId, workDir, signal: ac.signal },
      );
      if (result.sessionId) await this.setSession(result.sessionId);
      if (ac.signal.aborted) this.post({ type: 'done', stopReason: '已停止' });
    } catch (err) {
      this.post({ type: 'error', text: err instanceof Error ? err.message : String(err) });
    } finally {
      this.abort = undefined;
    }
  }

  private async handlePermission(client: DaemonClient, data: Record<string, string>): Promise<void> {
    const approvalId = data.approval_id || data.request_id;
    if (!approvalId) {
      this.post({ type: 'error', text: '权限请求缺少 approval_id' });
      return;
    }
    const decision = await this.requestApproval(approvalId, data);
    try {
      await client.respondPermission(approvalId, decision);
      this.post({ type: 'status', text: decision === 'deny' ? '已拒绝权限' : '已批准: ' + data.tool });
    } catch (err) {
      this.post({ type: 'error', text: '审批响应失败: ' + (err instanceof Error ? err.message : String(err)) });
    }
  }

  private requestApproval(id: string, data: Record<string, string>): Promise<Decision> {
    if (!this.view?.visible || !this.ready) return this.askPermission(data);
    return new Promise((resolve) => {
      this.approvals.set(id, resolve);
      this.post({ type: 'permission', id, tool: data.tool ?? 'tool', reason: data.reason, args: data.args });
    });
  }

  private async askPermission(data: Record<string, string>): Promise<Decision> {
    const tool = data.tool ?? 'tool';
    const reason = data.reason ? `\n${data.reason}` : '';
    const args = data.args ? `\n${data.args.slice(0, 200)}` : '';
    const choice = await vscode.window.showWarningMessage(
      `OpenTMD 请求权限: ${tool}${reason}${args}`,
      { modal: true },
      '允许一次',
      '本会话允许',
      '拒绝',
    );
    switch (choice) {
      case '允许一次': return 'allow_once';
      case '本会话允许': return 'allow_session';
      default: return 'deny';
    }
  }

  private async setSession(id: string | undefined): Promise<void> {
    this.sessionId = id;
    await this.ext.globalState.update('sessionId', id);
    this.post({ type: 'session', id: id?.slice(0, 8) ?? '—' });
    this.onSessionChange.fire(id);
  }

  async newSession(): Promise<void> {
    const client = new DaemonClient(daemonPort());
    if (!(await client.health())) {
      this.post({ type: 'error', text: 'Daemon 未运行' });
      return;
    }
    this.stop();
    await this.setSession(await client.newSession());
    this.post({ type: 'clear' });
  }

  async pickSession(): Promise<void> {
    const client = new DaemonClient(daemonPort());
    if (!(await client.health())) {
      vscode.window.showErrorMessage('Daemon 未运行，请执行 OpenTMD: Start Daemon');
      return;
    }
    const list = (await client.listSessions())
      .sort((a, b) => String(b.updated_at ?? '').localeCompare(String(a.updated_at ?? '')));
    if (!list.length) {
      vscode.window.showInformationMessage('暂无历史会话');
      return;
    }
    const pick = await vscode.window.showQuickPick(
      list.map((s) => ({
        label: s.title || s.id.slice(0, 8),
        description: s.id.slice(0, 8) + (s.id === this.sessionId ? ' (当前)' : ''),
        detail: s.updated_at ? new Date(s.updated_at).toLocaleString() : undefined,
        s,
      })),
      { placeHolder: '切换到历史会话' },
    );
    if (!pick) return;
    this.stop();
    await this.setSession(pick.s.id);
    this.post({ type: 'clear' });
    this.sendReplay(pick.s);
  }

  /** Prefill the input box; queues until the webview is ready. */
  prefill(text: string): void {
    this.dispatch({ type: 'prefill', text });
  }

  /** Fill and submit immediately. */
  async send(text: string): Promise<void> {
    await vscode.commands.executeCommand('opentmd.chatView.focus');
    this.dispatch({ type: 'send', text });
  }

  private dispatch(m: { type: string; text: string }): void {
    if (this.ready) this.post(m);
    else this.pending.push(m);
  }

  private html(webview: vscode.Webview, mediaRoot: vscode.Uri): string {
    const nonce = crypto.randomBytes(16).toString('base64');
    const css = webview.asWebviewUri(vscode.Uri.joinPath(mediaRoot, 'chat.css'));
    const js = webview.asWebviewUri(vscode.Uri.joinPath(mediaRoot, 'chat.js'));
    const csp = `default-src 'none'; style-src ${webview.cspSource}; script-src 'nonce-${nonce}';`;
    return `<!DOCTYPE html>
<html><head><meta charset="UTF-8">
<meta http-equiv="Content-Security-Policy" content="${csp}">
<link rel="stylesheet" href="${css}">
</head><body>
<div class="toolbar">session: <span id="sid">—</span><span class="grow"></span>
<button class="secondary" id="sessions" title="切换历史会话">历史</button>
<button class="secondary" id="new">新会话</button>
<button class="secondary" id="clear" title="清空显示">清屏</button></div>
<div id="log"><div id="welcome"><h3>OpenTMD</h3>
<div>描述你的需求，我会读取、搜索、编辑代码并运行命令。工具调用会以卡片形式展示。</div>
<div class="chips">
<button data-prompt="请概览这个项目的结构和主要模块">🗺 概览项目结构</button>
<button data-prompt="请检查当前工作区的 git 状态并总结改动">⎇ 总结当前改动</button>
<button data-prompt="请运行测试并修复失败的用例">🧪 运行测试并修复</button>
</div></div></div>
<div class="status" id="status"></div>
<div class="composer">
<div class="ctxrow"><button id="ctx" class="secondary" title="点击切换是否附带当前文件/选区">📎</button></div>
<div id="input"><textarea id="msg" rows="1" placeholder="Ask OpenTMD…  (Enter 发送 · Shift+Enter 换行 · ↑ 历史)"></textarea>
<div class="actions"><button id="send">Send</button><button id="stop" class="secondary" style="display:none">Stop</button></div></div>
</div>
<script nonce="${nonce}" src="${js}"></script>
</body></html>`;
  }
}
