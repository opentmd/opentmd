import * as vscode from 'vscode';
import { DaemonClient, daemonPort, spawnDaemon } from './daemonClient';
import { registerLspView } from './lspView';
import { registerMcpView } from './mcpView';
import { ChatViewProvider } from './chatView';

let chatProvider: ChatViewProvider | undefined;

function codePrompt(instruction: string): string | undefined {
  const editor = vscode.window.activeTextEditor;
  if (!editor || editor.selection.isEmpty) {
    vscode.window.showWarningMessage('请先选中代码');
    return undefined;
  }
  const doc = editor.document;
  const sel = editor.selection;
  const file = vscode.workspace.asRelativePath(doc.uri);
  return `${instruction}\n\n文件: ${file} (行 ${sel.start.line + 1}-${sel.end.line + 1})\n\`\`\`${doc.languageId}\n${doc.getText(sel)}\n\`\`\``;
}

async function askAboutSelection(instruction: string, autoSend: boolean): Promise<void> {
  const prompt = codePrompt(instruction);
  if (!prompt) return;
  await vscode.commands.executeCommand('opentmd.chatView.focus');
  if (autoSend) await chatProvider?.send(prompt);
  else chatProvider?.prefill(prompt);
}

function updateStatusBar(item: vscode.StatusBarItem, up: boolean, model?: string, busy = false): void {
  if (busy) {
    item.text = '$(sync~spin) OpenTMD';
    item.tooltip = 'OpenTMD 正在处理…（点击打开聊天）';
  } else if (up) {
    item.text = '$(hubot) OpenTMD' + (model ? ` · ${model}` : '');
    item.tooltip = 'OpenTMD daemon 运行中（点击打开聊天）';
  } else {
    item.text = '$(circle-slash) OpenTMD';
    item.tooltip = 'OpenTMD daemon 未运行（点击启动）';
  }
  item.command = up || busy ? 'opentmd.openChat' : 'opentmd.startDaemon';
}

export function activate(context: vscode.ExtensionContext): void {
  const provider = new ChatViewProvider(context);
  chatProvider = provider;
  registerLspView(context);
  registerMcpView(context);
  context.subscriptions.push(
    vscode.window.registerWebviewViewProvider(ChatViewProvider.viewType, provider, {
      webviewOptions: { retainContextWhenHidden: true },
    }),
  );

  const status = vscode.window.createStatusBarItem(vscode.StatusBarAlignment.Right, 100);
  updateStatusBar(status, false);
  status.show();
  context.subscriptions.push(status);

  let lastModel: string | undefined;
  const poll = async (): Promise<void> => {
    const client = new DaemonClient(daemonPort());
    const up = await client.health();
    if (up && !lastModel) {
      try { lastModel = (await client.getConfig()).model; } catch { /* ignore */ }
    }
    if (!up) lastModel = undefined;
    updateStatusBar(status, up, lastModel, provider.busy);
  };
  void poll();
  const timer = setInterval(() => void poll(), 5000);
  context.subscriptions.push({ dispose: () => clearInterval(timer) });

  const reg = (id: string, fn: (...a: any[]) => unknown): void => {
    context.subscriptions.push(vscode.commands.registerCommand(id, fn));
  };

  reg('opentmd.openChat', () => vscode.commands.executeCommand('opentmd.chatView.focus'));

  reg('opentmd.startDaemon', async () => {
    const cfg = vscode.workspace.getConfiguration('opentmd');
    const port = cfg.get<number>('daemonPort', 13456);
    const binary = cfg.get<string>('binaryPath', 'opentmd');
    const workDir = vscode.workspace.workspaceFolders?.[0]?.uri.fsPath;
    if (await new DaemonClient(port).health()) {
      vscode.window.showInformationMessage(`OpenTMD daemon 已在端口 ${port} 运行`);
      return;
    }
    if (await spawnDaemon(binary, port, workDir)) {
      vscode.window.showInformationMessage(`OpenTMD daemon 已启动 (port ${port})`);
    } else {
      vscode.window.showErrorMessage('启动 daemon 失败，请确认 opentmd 在 PATH 中或设置 opentmd.binaryPath');
    }
    void poll();
  });

  reg('opentmd.newConversation', async () => {
    await vscode.commands.executeCommand('opentmd.chatView.focus');
    await provider.newSession();
  });
  reg('opentmd.switchSession', () => provider.pickSession());
  reg('opentmd.stop', () => provider.stop());

  reg('opentmd.sendSelection', () => askAboutSelection('请解释这段代码：', false));
  reg('opentmd.explainSelection', () => askAboutSelection('请解释这段代码的作用与关键逻辑：', true));
  reg('opentmd.fixSelection', () => askAboutSelection('请找出这段代码中的 bug 并给出修复：', true));
  reg('opentmd.refactorSelection', () => askAboutSelection('请重构这段代码，保持行为不变并提升可读性：', true));
  reg('opentmd.testSelection', () => askAboutSelection('请为这段代码编写单元测试：', true));

  reg('opentmd.askAboutFile', async (uri?: vscode.Uri) => {
    const target = uri ?? vscode.window.activeTextEditor?.document.uri;
    if (!target) {
      vscode.window.showWarningMessage('没有可用的文件');
      return;
    }
    await vscode.commands.executeCommand('opentmd.chatView.focus');
    provider.prefill(`请阅读并分析文件 ${vscode.workspace.asRelativePath(target)}：`);
  });

  reg('opentmd.fixDiagnostics', async () => {
    const editor = vscode.window.activeTextEditor;
    if (!editor) return;
    const diags = vscode.languages.getDiagnostics(editor.document.uri)
      .filter((d) => d.severity <= vscode.DiagnosticSeverity.Warning);
    if (!diags.length) {
      vscode.window.showInformationMessage('当前文件没有错误或警告');
      return;
    }
    const list = diags.slice(0, 20)
      .map((d) => `- 行 ${d.range.start.line + 1}: ${d.message}`)
      .join('\n');
    await vscode.commands.executeCommand('opentmd.chatView.focus');
    await provider.send(
      `请修复文件 ${vscode.workspace.asRelativePath(editor.document.uri)} 中的以下诊断问题：\n${list}`,
    );
  });

  reg('opentmd.openWebUI', async () => {
    const port = daemonPort();
    if (!(await new DaemonClient(port).health())) {
      vscode.window.showErrorMessage('Daemon 未运行，请执行 OpenTMD: Start Daemon');
      return;
    }
    await vscode.env.openExternal(vscode.Uri.parse(`http://127.0.0.1:${port}/`));
  });

  reg('opentmd.openSettings', () =>
    vscode.commands.executeCommand('workbench.action.openSettings', '@ext:opentmd.opentmd-vscode'));

  context.subscriptions.push(
    vscode.workspace.onDidChangeConfiguration((e) => {
      if (e.affectsConfiguration('opentmd.daemonPort')) { lastModel = undefined; void poll(); }
    }),
  );
}

export function deactivate(): void {}
