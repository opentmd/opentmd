(() => {
  'use strict';

  const html = document.documentElement;
  const $ = (sel, root = document) => root.querySelector(sel);
  const $$ = (sel, root = document) => Array.from(root.querySelectorAll(sel));

  // ---------------------------------------------------------------- theme
  function applyTheme(light, persist) {
    html.classList.toggle('light', light);
    const btn = $('#themeBtn');
    if (btn) {
      btn.textContent = light ? '☀' : '☾';
      btn.setAttribute('aria-label', light ? '切换到深色模式' : '切换到浅色模式');
    }
    if (persist) {
      try {
        localStorage.setItem('opentmd_theme', light ? 'light' : 'dark');
      } catch (_) {}
    }
  }

  function initialTheme() {
    try {
      const saved = localStorage.getItem('opentmd_theme');
      if (saved === 'light' || saved === 'dark') return saved === 'light';
    } catch (_) {}
    return window.matchMedia('(prefers-color-scheme: light)').matches;
  }
  applyTheme(initialTheme(), false);

  async function copyText(text) {
    try {
      await navigator.clipboard.writeText(text);
      return true;
    } catch (_) {
      const ta = document.createElement('textarea');
      ta.value = text;
      ta.style.position = 'fixed';
      ta.style.opacity = '0';
      document.body.appendChild(ta);
      ta.select();
      let ok = false;
      try {
        ok = document.execCommand('copy');
      } catch (_) {}
      ta.remove();
      return ok;
    }
  }

  document.addEventListener('DOMContentLoaded', () => {
    $('#themeBtn')?.addEventListener('click', () => {
      applyTheme(!html.classList.contains('light'), true);
    });

    initSidebar();
    initSearch();
    initCopyButtons();
    initTocHighlight();
  });

  // -------------------------------------------------------------- sidebar
  function initSidebar() {
    const side = $('#dside');
    const toggle = $('#sbToggle');
    const backdrop = $('#sbBackdrop');
    if (!side || !toggle) return;

    function setOpen(open) {
      side.classList.toggle('open', open);
      document.body.classList.toggle('sb-open', open);
      toggle.textContent = open ? '✕' : '☰';
      toggle.setAttribute('aria-expanded', open ? 'true' : 'false');
      toggle.setAttribute('aria-label', open ? '关闭目录' : '打开目录');
      if (backdrop) backdrop.hidden = !open;
    }

    toggle.addEventListener('click', () => setOpen(!side.classList.contains('open')));
    backdrop?.addEventListener('click', () => setOpen(false));
    $$('a', side).forEach((a) => a.addEventListener('click', () => setOpen(false)));
    window.addEventListener('resize', () => {
      if (window.innerWidth > 900) setOpen(false);
    });
    document.addEventListener('keydown', (e) => {
      if (e.key === 'Escape' && side.classList.contains('open')) setOpen(false);
    });
  }

  // ----------------------------------------------------------------- copy
  function initCopyButtons() {
    $$('.copy-btn').forEach((btn) => {
      btn.addEventListener('click', async () => {
        const block = btn.closest('.code-block');
        const code = block && $('code', block);
        if (!code) return;
        const ok = await copyText(code.innerText);
        const old = btn.textContent;
        btn.textContent = ok ? '已复制 ✓' : '复制失败';
        btn.classList.toggle('done', ok);
        setTimeout(() => {
          btn.textContent = old;
          btn.classList.remove('done');
        }, 1600);
      });
    });
  }

  // ------------------------------------------------------------------ toc
  function initTocHighlight() {
    const links = $$('.dtoc .toc-link');
    if (!links.length) return;
    const map = new Map();
    links.forEach((a) => {
      const id = decodeURIComponent(a.getAttribute('href') || '').replace(/^#/, '');
      const target = id && document.getElementById(id);
      if (target) map.set(target, a);
    });
    if (!map.size || !('IntersectionObserver' in window)) return;

    const visible = new Set();
    const observer = new IntersectionObserver(
      (entries) => {
        entries.forEach((entry) => {
          if (entry.isIntersecting) visible.add(entry.target);
          else visible.delete(entry.target);
        });
        let current = null;
        for (const [el, a] of map) {
          if (visible.has(el)) {
            current = a;
            break;
          }
        }
        if (!current) {
          // Fall back to the last heading above the viewport top.
          const y = window.scrollY + 90;
          for (const [el, a] of map) {
            if (el.getBoundingClientRect().top + window.scrollY <= y) current = a;
          }
        }
        if (!current) return;
        links.forEach((a) => a.classList.toggle('active', a === current));
      },
      { rootMargin: '-80px 0px -65% 0px', threshold: [0, 1] },
    );
    map.forEach((_, el) => observer.observe(el));
  }

  // ---------------------------------------------------------------- search
  let searchData = null;
  let searchLoading = null;
  let lastFocus = null;

  function esc(s) {
    return String(s).replace(/[&<>"']/g, (c) => ({
      '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;',
    }[c]));
  }

  async function loadSearch() {
    if (searchData) return searchData;
    if (searchLoading) return searchLoading;
    searchLoading = fetch('../search-index.zh.json', { cache: 'no-cache' })
      .then((r) => {
        if (!r.ok) throw new Error(`HTTP ${r.status}`);
        return r.json();
      })
      .then((data) => {
        searchData = data && Array.isArray(data.pages) ? data : { pages: [] };
        return searchData;
      })
      .catch((err) => {
        console.warn('[docs] search index:', err);
        searchData = { pages: [] };
        return searchData;
      })
      .finally(() => {
        searchLoading = null;
      });
    return searchLoading;
  }

  function tokenize(q) {
    return q.toLowerCase().split(/\s+/).filter(Boolean).slice(0, 6);
  }

  function scorePage(page, terms) {
    const title = (page.title || '').toLowerCase();
    const group = (page.group || '').toLowerCase();
    const headings = (page.headings || []).join(' ').toLowerCase();
    const body = (page.body || '').toLowerCase();
    let score = 0;
    for (const term of terms) {
      if (title === term) score += 60;
      else if (title.includes(term)) score += 36;
      if (headings.includes(term)) score += 14;
      if (group.includes(term)) score += 6;
      if (body.includes(term)) score += 4;
    }
    return score;
  }

  function snippet(page, terms) {
    const body = page.body || '';
    if (!body) return '';
    const lower = body.toLowerCase();
    let at = -1;
    for (const term of terms) {
      const i = lower.indexOf(term);
      if (i >= 0 && (at < 0 || i < at)) at = i;
    }
    if (at < 0) at = 0;
    const start = Math.max(0, at - 48);
    const raw = body.slice(start, start + 168);
    let out = esc(raw);
    for (const term of terms) {
      try {
        out = out.replace(new RegExp(`(${term.replace(/[.*+?^${}()|[\]\\]/g, '\\$&')})`, 'ig'), '<mark>$1</mark>');
      } catch (_) {}
    }
    return (start > 0 ? '…' : '') + out + (start + 168 < body.length ? '…' : '');
  }

  function initSearch() {
    const modal = $('#searchModal');
    const input = $('#searchInput');
    const results = $('#searchResults');
    if (!modal || !input || !results) return;

    let selected = 0;
    let items = [];

    function isOpen() {
      return modal.classList.contains('open');
    }

    function close() {
      modal.classList.remove('open');
      modal.setAttribute('aria-hidden', 'true');
      if (lastFocus && typeof lastFocus.focus === 'function') lastFocus.focus();
    }

    function open() {
      lastFocus = document.activeElement;
      modal.classList.add('open');
      modal.setAttribute('aria-hidden', 'false');
      input.value = '';
      render('');
      input.focus();
      loadSearch().then(() => render(input.value));
    }

    function render(q) {
      const pages = searchData?.pages || [];
      const terms = tokenize(q);
      if (!q.trim()) {
        items = pages.slice(0, 10);
      } else {
        items = pages
          .map((p) => ({ p, score: scorePage(p, terms) }))
          .filter((x) => x.score > 0)
          .sort((a, b) => b.score - a.score || a.p.title.localeCompare(b.p.title))
          .slice(0, 12)
          .map((x) => x.p);
      }
      selected = 0;
      if (!items.length) {
        results.innerHTML = `<div class="search-empty">${q.trim() ? `没有匹配 “${esc(q.trim())}” 的结果` : '没有可搜索的页面'}</div>`;
        return;
      }
      const list = items
        .map((p, i) => {
          const desc = terms.length ? snippet(p, terms) : '';
          return `<a class="search-item${i === 0 ? ' active' : ''}" role="option" aria-selected="${i === 0 ? 'true' : 'false'}" href="${esc(p.url)}" data-index="${i}">
            <strong>${esc(p.title)}</strong><small>${esc(p.group)}</small>
            ${desc ? `<p>${desc}</p>` : ''}
          </a>`;
        })
        .join('');
      results.innerHTML = `<div class="search-count">共 ${items.length} 个结果${q.trim() ? '' : '（最近优先）'}</div>` + list;
    }

    function move(delta) {
      if (!items.length) return;
      selected = Math.max(0, Math.min(items.length - 1, selected + delta));
      $$('.search-item', results).forEach((el, i) => {
        const on = i === selected;
        el.classList.toggle('active', on);
        el.setAttribute('aria-selected', on ? 'true' : 'false');
        if (on) el.scrollIntoView({ block: 'nearest' });
      });
    }

    $$('[data-open-search]').forEach((el) => el.addEventListener('click', open));
    $('.search-modal-bg', modal)?.addEventListener('click', close);

    input.addEventListener('input', () => {
      if (!searchData) {
        loadSearch().then(() => render(input.value));
      } else {
        render(input.value);
      }
    });

    input.addEventListener('keydown', (e) => {
      if (e.key === 'Escape') {
        e.preventDefault();
        close();
      } else if (e.key === 'ArrowDown') {
        e.preventDefault();
        move(1);
      } else if (e.key === 'ArrowUp') {
        e.preventDefault();
        move(-1);
      } else if (e.key === 'Enter') {
        e.preventDefault();
        if (items[selected]) location.href = items[selected].url;
      }
    });

    results.addEventListener('click', (e) => {
      const a = e.target.closest('.search-item');
      if (a) close();
    });

    document.addEventListener('keydown', (e) => {
      const target = e.target;
      const typing = target && (target.tagName === 'INPUT' || target.tagName === 'TEXTAREA' || target.isContentEditable);
      if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === 'k') {
        e.preventDefault();
        isOpen() ? close() : open();
      } else if (e.key === '/' && !typing && !isOpen() && !e.metaKey && !e.ctrlKey && !e.altKey) {
        e.preventDefault();
        open();
      } else if (e.key === 'Escape' && isOpen()) {
        close();
      }
    });
  }
})();
