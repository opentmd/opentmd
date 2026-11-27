(() => {
  'use strict';
  const html = document.documentElement;

  function applyTheme(light, persist) {
    html.classList.toggle('light', light);
    const btn = document.getElementById('themeBtn');
    if (btn) {
      btn.textContent = light ? '☀' : '☾';
      btn.setAttribute('aria-label', light ? '切换到深色' : '切换到浅色');
    }
    if (persist) {
      try {
        localStorage.setItem('opentmd_theme', light ? 'light' : 'dark');
      } catch (_) {}
    }
  }

  let initialLight;
  try {
    const saved = localStorage.getItem('opentmd_theme');
    initialLight = saved ? saved === 'light' : window.matchMedia('(prefers-color-scheme: light)').matches;
  } catch (_) {
    initialLight = window.matchMedia('(prefers-color-scheme: light)').matches;
  }
  applyTheme(initialLight, false);

  document.getElementById('themeBtn')?.addEventListener('click', () => {
    applyTheme(!html.classList.contains('light'), true);
  });

  document.querySelectorAll('[data-copy-target]').forEach((btn) => {
    btn.addEventListener('click', async () => {
      const target = document.querySelector(btn.getAttribute('data-copy-target'));
      if (!target) return;
      const text = target.innerText.replace(/ /g, ' ');
      try {
        await navigator.clipboard.writeText(text);
        const old = btn.textContent;
        btn.textContent = '已复制 ✓';
        setTimeout(() => (btn.textContent = old), 1600);
      } catch (_) {
        btn.textContent = '复制失败';
        setTimeout(() => (btn.textContent = '复制安装命令'), 1600);
      }
    });
  });
})();
