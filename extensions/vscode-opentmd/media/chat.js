(function () {
  const vscode = acquireVsCodeApi();
  const $ = (id) => document.getElementById(id);
  const log = $('log');
  const status = $('status');
  const msg = $('msg');
  const sid = $('sid');
  const sendBtn = $('send');
  const stopBtn = $('stop');
  const ctxChip = $('ctx');
  const welcome = $('welcome');
  const TICK = String.fromCharCode(96);
  const FENCE = TICK.repeat(3);

  let busy = false;
  let current = null; // streaming assistant text { el, raw }
  let renderTimer = null;
  let legacyTimer = null;
  let turnEl = null; // container for the current assistant turn
  const tools = new Map(); // id -> card record
  const history = [];
  let histIdx = -1;

  const ICONS = {
    read: '📄', edit: '✏️', write: '📝', search: '🔍', shell: '▶', web: '🌐',
    list: '📁', task: '🧩', mcp: '🔌', git: '⎇', todo: '☑', generic: '⚙',
  };
  const KIND = {
    read_file: 'read', read: 'read', open_file: 'read', read_symbol: 'read', fetch_output: 'read',
    edit_file: 'edit', search_replace: 'edit', apply_patch: 'edit', import_patch: 'edit', parallel_edit_files: 'edit',
    write_file: 'write', write: 'write',
    grep: 'search', glob: 'search', ast_grep: 'search', find_references: 'search', list_symbols: 'search',
    trace_callers: 'search', trace_callees: 'search', trace_chain: 'search', blast_radius: 'search', recall: 'search',
    list_directory: 'list', file_dependencies: 'list', repo_architecture: 'list', list_sessions: 'list', list_skills: 'list',
    bash: 'shell', run_shell: 'shell', pwsh: 'shell', bash_start: 'shell', bash_poll: 'shell', bash_kill: 'shell',
    web_fetch: 'web', web_search: 'web',
    task: 'task', use_skill: 'task',
    git_status: 'git', diagnostics: 'git',
    todo: 'todo', todowrite: 'todo', todo_sources: 'todo',
  };
  const VERB = {
    read: '读取', edit: '编辑', write: '写入', search: '搜索', shell: '运行', web: '访问',
    list: '浏览', task: '委派', mcp: 'MCP', git: '检查', todo: '任务', generic: '',
  };

  function esc(s) {
    return String(s).replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;');
  }

  function inline(text) {
    let out = esc(text);
    out = out.replace(new RegExp(TICK + '([^' + TICK + '\\n]+)' + TICK, 'g'), '<code class="inline">$1</code>');
    out = out.replace(/\*\*([^*\n]+)\*\*/g, '<strong>$1</strong>');
    return out;
  }

  function el(tag, cls, text) {
    const e = document.createElement(tag);
    if (cls) e.className = cls;
    if (text !== undefined) e.textContent = text;
    return e;
  }

  // Markdown-lite: fenced code blocks (copy / insert / new file) + inline code/bold.
  function render(raw) {
    const frag = document.createDocumentFragment();
    raw.split(FENCE).forEach((part, i) => {
      if (i % 2 === 0) {
        const t = part.replace(/^\n+|\n+$/g, '');
        if (!t) return;
        const p = el('p');
        p.innerHTML = inline(t);
        frag.appendChild(p);
        return;
      }
      const nl = part.indexOf('\n');
      const lang = nl >= 0 ? part.slice(0, nl).trim() : '';
      const code = nl >= 0 ? part.slice(nl + 1).replace(/\n$/, '') : part;
      const bar = el('div', 'codebar');
      bar.appendChild(el('span', '', lang || 'code'));
      const btns = el('span');
      for (const [text, type] of [['复制', 'copy'], ['插入', 'insert'], ['新文件', 'newfile']]) {
        const b = el('button', 'mini', text);
        b.onclick = () => vscode.postMessage({ type, text: code, lang });
        btns.appendChild(b);
      }
      bar.appendChild(btns);
      const pre = el('pre');
      pre.appendChild(el('code', '', code));
      frag.append(bar, pre);
    });
    return frag;
  }

  function scroll() { log.scrollTop = log.scrollHeight; }
  function hideWelcome() { if (welcome) welcome.style.display = 'none'; }
  function resetLog() {
    log.replaceChildren(welcome);
    welcome.style.display = '';
    turnEl = null; current = null; tools.clear();
  }

  function addBlock(cls, text) {
    hideWelcome();
    const e = el('div', 'msg ' + cls, text);
    log.appendChild(e);
    scroll();
    return e;
  }

  function ensureTurn() {
    if (!turnEl) {
      hideWelcome();
      turnEl = el('div', 'msg assistant');
      log.appendChild(turnEl);
    }
    return turnEl;
  }

  function flush() {
    renderTimer = null;
    if (!current) return;
    current.el.replaceChildren(render(current.raw));
    scroll();
  }

  function closeText() {
    if (renderTimer) { clearTimeout(renderTimer); flush(); }
    current = null;
  }

  function setBusy(v) {
    busy = v;
    sendBtn.disabled = v;
    stopBtn.style.display = v ? '' : 'none';
  }

  // ---------- tool cards ----------
  function parseArgs(a) {
    if (a && typeof a === 'object') return a;
    try { return JSON.parse(a || '{}'); } catch (e) { return {}; }
  }

  function kindOf(name) {
    if (name.indexOf('mcp__') === 0) return 'mcp';
    return KIND[name] || 'generic';
  }

  function pick(o, keys) {
    for (const k of keys) if (typeof o[k] === 'string' && o[k]) return o[k];
    return '';
  }

  function short(s, n) {
    s = String(s).replace(/\s+/g, ' ').trim();
    return s.length > n ? s.slice(0, n) + '…' : s;
  }

  function clip(s, n) { return s.length > n ? s.slice(0, n) + '\n…' : s; }

  function describe(name, args) {
    const kind = kindOf(name);
    const path = pick(args, ['path', 'file_path', 'file']);
    let target = path || pick(args, ['command', 'cmd', 'pattern', 'query', 'url', 'symbol', 'name', 'description', 'prompt', 'action']);
    let label = name;
    if (kind === 'mcp') label = name.split('__').slice(1).join(' · ');
    else if (VERB[kind]) label = VERB[kind];
    if (kind === 'shell') target = '$ ' + target;
    if (kind === 'search' && args.path && args.pattern) target = args.pattern + '  in ' + args.path;
    return { kind, label, target: short(target, 90), path };
  }

  function diffView(args) {
    const oldS = args.old_string, newS = args.new_string;
    if (typeof oldS !== 'string' && typeof newS !== 'string') return null;
    const box = el('div', 'diff');
    const add = (cls, text) => {
      for (const line of String(text).split('\n')) box.appendChild(el('div', 'dl ' + cls, (cls === 'del' ? '- ' : '+ ') + line));
    };
    if (oldS) add('del', oldS);
    if (newS) add('add', newS);
    return box;
  }

  function codeBox(text) {
    const pre = el('pre');
    pre.appendChild(el('code', '', text));
    return pre;
  }

  function createCard(id, name, rawArgs) {
    closeText();
    const args = parseArgs(rawArgs);
    const d = describe(name, args);
    const card = el('details', 'tool running kind-' + d.kind);
    const sum = el('summary');
    sum.appendChild(el('span', 'ticon', ICONS[d.kind]));
    sum.appendChild(el('span', 'tlabel', d.label));
    const tgt = el('span', 'ttarget', d.target);
    if (d.path) {
      tgt.classList.add('link');
      tgt.title = '在编辑器中打开 ' + d.path;
      tgt.onclick = (e) => {
        e.preventDefault(); e.stopPropagation();
        vscode.postMessage({ type: 'open_file', path: d.path, line: args.offset || args.line });
      };
    }
    sum.appendChild(tgt);
    const meta = el('span', 'tmeta');
    sum.appendChild(meta);
    const st = el('span', 'tstate');
    st.innerHTML = '<span class="spin"></span>';
    sum.appendChild(st);
    card.appendChild(sum);

    const body = el('div', 'tbody');
    const diff = (d.kind === 'edit' || d.kind === 'write') ? diffView(args) : null;
    if (diff) body.appendChild(diff);
    else if (d.kind === 'write' && typeof args.content === 'string') body.appendChild(codeBox(clip(args.content, 4000)));
    else if (d.kind === 'shell' && pick(args, ['command', 'cmd'])) body.appendChild(codeBox(pick(args, ['command', 'cmd'])));
    else if (Object.keys(args).length) {
      body.appendChild(el('div', 'tsec', '参数'));
      body.appendChild(codeBox(JSON.stringify(args, null, 2)));
    }
    const out = el('div', 'tout');
    body.appendChild(out);
    card.appendChild(body);
    ensureTurn().appendChild(card);
    scroll();
    const rec = { el: card, st, out, meta, started: Date.now(), name };
    tools.set(id, rec);
    return rec;
  }

  function finishCard(id, name, output, isError) {
    const rec = tools.get(id) || createCard(id, name, '{}');
    const secs = (Date.now() - rec.started) / 1000;
    rec.el.classList.remove('running');
    rec.el.classList.add(isError ? 'err' : 'ok');
    rec.st.textContent = (isError ? '✗ ' : '✓ ') + (secs >= 1 ? secs.toFixed(1) + 's' : '');
    if (output) {
      rec.out.appendChild(el('div', 'tsec', isError ? '错误' : '输出'));
      rec.out.appendChild(codeBox(output));
      const k = kindOf(rec.name);
      if (!isError && (k === 'read' || k === 'search' || k === 'list')) {
        rec.meta.textContent = output.split('\n').length + ' 行';
      }
    }
    if (isError) rec.el.open = true;
    tools.delete(id);
    scroll();
  }

  // ---------- permission card ----------
  function addPermission(m) {
    closeText();
    const card = el('div', 'perm');
    card.appendChild(el('div', 'ptitle', '⚠ 请求权限: ' + m.tool));
    if (m.reason) card.appendChild(el('div', 'preason', m.reason));
    if (m.args) {
      const a = parseArgs(m.args);
      card.appendChild(codeBox(typeof a.command === 'string' ? a.command : clip(m.args, 600)));
    }
    const row = el('div', 'prow');
    for (const [text, dec, cls] of [['允许一次', 'allow_once', ''], ['本会话允许', 'allow_session', 'secondary'], ['拒绝', 'deny', 'danger']]) {
      const b = el('button', cls, text);
      b.onclick = () => {
        vscode.postMessage({ type: 'permission', id: m.id, decision: dec });
        row.replaceChildren(el('span', 'pdone', dec === 'deny' ? '已拒绝' : '已允许' + (dec === 'allow_session' ? '（本会话）' : '')));
        card.classList.add('resolved');
      };
      row.appendChild(b);
    }
    card.appendChild(row);
    ensureTurn().appendChild(card);
    scroll();
  }

  // ---------- chat ----------
  function sendChat(text) {
    text = (text !== undefined ? text : msg.value).trim();
    if (!text || busy) return;
    history.push(text);
    histIdx = history.length;
    addBlock('user', text);
    turnEl = null; current = null;
    status.textContent = 'Thinking…';
    setBusy(true);
    vscode.postMessage({ type: 'chat', text });
    msg.value = '';
    autosize();
  }

  function endTurn() {
    closeText();
    for (const [id, rec] of tools) {
      rec.el.classList.remove('running');
      rec.st.textContent = '—';
      tools.delete(id);
    }
    if (legacyTimer) { clearTimeout(legacyTimer); legacyTimer = null; }
    turnEl = null;
    setBusy(false);
  }

  function autosize() {
    msg.style.height = 'auto';
    msg.style.height = Math.min(msg.scrollHeight, 160) + 'px';
  }

  sendBtn.onclick = () => sendChat();
  stopBtn.onclick = () => vscode.postMessage({ type: 'stop' });
  $('new').onclick = () => vscode.postMessage({ type: 'new_session' });
  $('sessions').onclick = () => vscode.postMessage({ type: 'pick_session' });
  $('clear').onclick = resetLog;
  ctxChip.onclick = () => vscode.postMessage({ type: 'toggle_context' });
  document.querySelectorAll('[data-prompt]').forEach((b) => { b.onclick = () => sendChat(b.dataset.prompt); });
  msg.addEventListener('input', autosize);
  msg.addEventListener('keydown', (e) => {
    if (e.key === 'Enter' && !e.shiftKey && !e.isComposing) { e.preventDefault(); sendChat(); }
    if (e.key === 'ArrowUp' && msg.value === '' && history.length) {
      histIdx = Math.max(0, histIdx - 1);
      msg.value = history[histIdx] || '';
    }
    if (e.key === 'Escape' && busy) vscode.postMessage({ type: 'stop' });
  });

  window.addEventListener('message', (e) => {
    const m = e.data;
    switch (m.type) {
      case 'delta':
        if (legacyTimer) { clearTimeout(legacyTimer); legacyTimer = null; }
        if (!current) { current = { el: el('div', 'text'), raw: '' }; ensureTurn().appendChild(current.el); }
        current.raw += m.text;
        status.textContent = '';
        if (!renderTimer) renderTimer = setTimeout(flush, 60);
        break;
      case 'status':
        status.textContent = m.text;
        // Older daemons only send tool_start; fall back to a plain line if no structured event follows.
        if (legacyTimer) clearTimeout(legacyTimer);
        legacyTimer = setTimeout(() => {
          closeText();
          ensureTurn().appendChild(el('div', 'tool-legacy', m.text));
          scroll();
        }, 400);
        break;
      case 'tool_call':
        if (legacyTimer) { clearTimeout(legacyTimer); legacyTimer = null; }
        createCard(m.id, m.name, m.arguments);
        status.textContent = '运行 ' + m.name + '…';
        break;
      case 'tool_result':
        finishCard(m.id, m.name, m.output, m.is_error);
        status.textContent = 'Thinking…';
        break;
      case 'permission': addPermission(m); break;
      case 'lsp': addBlock('lsp' + (String(m.text).charAt(0) === '×' ? ' err' : ''), m.text); break;
      case 'error': addBlock('error', m.text); endTurn(); status.textContent = ''; break;
      case 'done':
        endTurn();
        status.textContent = (m.stopReason && m.stopReason !== 'complete') ? ('结束: ' + m.stopReason) : '';
        break;
      case 'session': sid.textContent = m.id; break;
      case 'context':
        ctxChip.textContent = m.label;
        ctxChip.classList.toggle('off', !m.on);
        ctxChip.title = m.title || '';
        break;
      case 'clear': resetLog(); status.textContent = ''; setBusy(false); break;
      case 'prefill': msg.value = m.text || ''; autosize(); msg.focus(); break;
      case 'send': sendChat(m.text || ''); break;
      case 'replay':
        resetLog();
        hideWelcome();
        for (const t of m.turns) {
          const b = el('div', 'msg ' + (t.role === 'user' ? 'user' : 'assistant'));
          if (t.role === 'user') b.textContent = t.text; else b.appendChild(render(t.text));
          log.appendChild(b);
        }
        scroll();
        break;
    }
  });

  vscode.postMessage({ type: 'ready' });
})();
