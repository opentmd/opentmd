#!/usr/bin/env node
/**
 * Build the OpenTMD documentation site from docs/**\/*.md.
 *
 * Output: docs/site/dist/
 *   index.html             landing page
 *   zh/*.html              documentation pages
 *   assets/*               CSS / JS / images
 *   404.html robots.txt sitemap.xml
 *   search-index.zh.json
 */
import { promises as fs } from 'node:fs';
import { execFileSync } from 'node:child_process';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import { marked } from 'marked';

const __dirname = path.dirname(fileURLToPath(import.meta.url));
const DOCS_ROOT = path.resolve(__dirname, '..');
const REPO_ROOT = path.resolve(DOCS_ROOT, '..');
const DIST = path.join(__dirname, 'dist');
const ASSETS = path.join(__dirname, 'assets');

const nav = JSON.parse(await fs.readFile(path.join(__dirname, 'nav.json'), 'utf8'));
const SITE_URL = (nav.siteUrl || 'https://www.opentmd.com').replace(/\/+$/, '');
const REPO_URL = nav.repoUrl || 'https://github.com/opentmd/opentmd-cli';
const BRANCH = nav.branch || 'master';
const SITE_NAME = nav.siteName || 'OpenTMD';
const LANG = nav.lang || 'zh-CN';
const SITE_DESC =
  nav.description ||
  'OpenTMD — 开源终端 AI 编码助手：Go 单二进制、多 Provider、TUI / Headless / Daemon / WebUI。';

marked.setOptions({ gfm: true, breaks: false });

const ITEMS = nav.groups.flatMap((g) =>
  g.items.map((item) => ({ ...item, group: g.title, groupId: g.id })),
);
const SRC_TO_ITEM = new Map(ITEMS.map((i) => [path.posix.normalize(i.src), i]));

const escapeHtml = (s) =>
  String(s)
    .replace(/&/g, '&amp;')
    .replace(/</g, '&lt;')
    .replace(/>/g, '&gt;')
    .replace(/"/g, '&quot;');

const escapeAttr = escapeHtml;

const decodeEntities = (s) =>
  String(s)
    .replace(/&lt;/g, '<')
    .replace(/&gt;/g, '>')
    .replace(/&quot;/g, '"')
    .replace(/&#39;/g, "'")
    .replace(/&amp;/g, '&');

function slugify(text, used) {
  let base = decodeEntities(text)
    .toLowerCase()
    .replace(/<[^>]+>/g, '')
    .replace(/[`*_~]/g, '')
    .replace(/[^\p{L}\p{N}\s_-]+/gu, '')
    .trim()
    .replace(/\s+/g, '-')
    .replace(/-+/g, '-')
    .replace(/^-|-$/g, '');
  if (!base) base = 'section';
  let slug = base;
  let n = 2;
  while (used.has(slug)) slug = `${base}-${n++}`;
  used.add(slug);
  return slug;
}

function isAbsolute(href) {
  return /^[a-z][a-z0-9+.-]*:/i.test(href) || href.startsWith('//') || href.startsWith('#');
}

function gitLastUpdated(src) {
  try {
    const out = execFileSync('git', ['log', '-1', '--format=%cs', '--', `docs/${src}`], {
      cwd: REPO_ROOT,
      encoding: 'utf8',
      stdio: ['ignore', 'pipe', 'ignore'],
    }).trim();
    return out || null;
  } catch {
    return null;
  }
}

async function fileDate(absPath) {
  try {
    const st = await fs.stat(absPath);
    return st.mtime.toISOString().slice(0, 10);
  } catch {
    return null;
  }
}

const assetJobs = new Map(); // dist-relative target -> absolute source

/**
 * Rewrite one markdown link for the static site.
 * pageSrc is relative to docs/ (e.g. user-guide/usage.md).
 */
function rewriteLink(href, pageSrc) {
  if (isAbsolute(href)) return null;
  const hashIdx = href.indexOf('#');
  const rawPath = hashIdx >= 0 ? href.slice(0, hashIdx) : href;
  const hash = hashIdx >= 0 ? href.slice(hashIdx) : '';
  if (rawPath === '') return null;

  let pathPart;
  try {
    pathPart = decodeURI(rawPath);
  } catch {
    pathPart = rawPath;
  }
  const target = path.posix.normalize(path.posix.join(path.posix.dirname(pageSrc), pathPart));

  if (/\.mdx?$/i.test(pathPart)) {
    const item = SRC_TO_ITEM.get(target);
    if (item) return `href="./${item.slug}.html${hash}"`;
    const abs = path.resolve(DOCS_ROOT, target);
    const repoRel = path.relative(REPO_ROOT, abs).split(path.sep).join('/');
    return `href="${REPO_URL}/blob/${BRANCH}/${encodeURI(repoRel)}${hash}"`;
  }

  if (target.startsWith('..')) {
    const abs = path.resolve(DOCS_ROOT, target);
    const repoRel = path.relative(REPO_ROOT, abs).split(path.sep).join('/');
    return `href="${REPO_URL}/blob/${BRANCH}/${encodeURI(repoRel)}${hash}"`;
  }

  const distRel = target.split(path.sep).join('/');
  assetJobs.set(distRel, path.resolve(DOCS_ROOT, target));
  return `href="./${distRel}${hash}"`;
}

function rewriteImage(src, pageSrc) {
  if (isAbsolute(src) || src.startsWith('data:')) return null;
  let pathPart;
  try {
    pathPart = decodeURI(src);
  } catch {
    pathPart = src;
  }
  const target = path.posix.normalize(path.posix.join(path.posix.dirname(pageSrc), pathPart));
  if (target.startsWith('..')) {
    const abs = path.resolve(DOCS_ROOT, target);
    const repoRel = path.relative(REPO_ROOT, abs).split(path.sep).join('/');
    return `src="${REPO_URL}/raw/${BRANCH}/${repoRel}"`;
  }
  assetJobs.set(target.split(path.sep).join('/'), path.resolve(DOCS_ROOT, target));
  return `src="./${target.split(path.sep).join('/')}"`;
}

function mdToHtml(md, pageSrc) {
  let html = marked.parse(md);

  html = html.replace(/href="([^"]*)"/g, (m, href) => {
    const out = rewriteLink(href, pageSrc);
    return out === null ? m : out;
  });
  html = html.replace(/src="([^"]*)"/g, (m, src) => {
    const out = rewriteImage(src, pageSrc);
    return out === null ? m : out;
  });

  const headings = [];
  const used = new Set();
  html = html.replace(/<h([1-6])>([\s\S]*?)<\/h\1>/g, (m, level, inner) => {
    const text = decodeEntities(inner.replace(/<[^>]+>/g, '')).trim();
    const id = slugify(text, used);
    const depth = Number(level);
    if (depth === 2 || depth === 3) headings.push({ depth, id, text });
    return `<h${level} id="${escapeAttr(id)}">${inner}<a class="anchor" href="#${escapeAttr(id)}" aria-hidden="true" tabindex="-1">#</a></h${level}>`;
  });

  html = html.replace(
    /<pre><code(?: class="language-([^"]+)")?>([\s\S]*?)<\/code><\/pre>/g,
    (m, lang, code) =>
      `<div class="code-block" data-lang="${escapeAttr(lang || 'text')}">` +
      `<button class="copy-btn" type="button" aria-label="复制代码">复制</button>` +
      `<pre><code${lang ? ` class="language-${escapeAttr(lang)}"` : ''}>${code}</code></pre></div>`,
  );

  html = html.replace(/<table>[\s\S]*?<\/table>/g, (m) => `<div class="table-wrap">${m}</div>`);

  html = html.replace(/<a href="(https?:[^"]+)"([^>]*)>/g, (m, href, rest) => {
    if (/target=/.test(rest)) return m;
    return `<a href="${href}"${rest} target="_blank" rel="noopener noreferrer">`;
  });

  return { html, headings };
}

function plainText(html) {
  const cleaned = html
    .replace(/<script[\s\S]*?<\/script>/g, ' ')
    .replace(/<a class="anchor"[\s\S]*?<\/a>/g, ' ')
    .replace(/<button[\s\S]*?<\/button>/g, ' ')
    .replace(/<h1[\s\S]*?<\/h1>/g, ' ');
  return decodeEntities(cleaned.replace(/<[^>]+>/g, ' '))
    .replace(/\s+/g, ' ')
    .trim();
}

function renderSidebar(activeSlug) {
  return nav.groups
    .map((g) => {
      const links = g.items
        .map((item) => {
          const active = item.slug === activeSlug;
          return `<a class="dside-link${active ? ' active' : ''}" href="./${item.slug}.html" data-slug="${item.slug}"${active ? ' aria-current="page"' : ''}>${escapeHtml(item.title)}</a>`;
        })
        .join('\n');
      return `<div class="dside-group"><div class="dside-group-t">${escapeHtml(g.title)}</div>${links}</div>`;
    })
    .join('\n');
}

function renderToc(headings) {
  if (!headings.length) return '';
  const links = headings
    .map(
      (h) =>
        `<a class="toc-link toc-l${h.depth}" href="#${escapeAttr(h.id)}">${escapeHtml(h.text)}</a>`,
    )
    .join('\n');
  return `<div class="dtoc-title">本页目录</div>\n${links}`;
}

function renderPrevNext(item) {
  const idx = ITEMS.findIndex((i) => i.slug === item.slug);
  const prev = idx > 0 ? ITEMS[idx - 1] : null;
  const next = idx >= 0 && idx < ITEMS.length - 1 ? ITEMS[idx + 1] : null;
  if (!prev && !next) return '';
  const link = (i, dir) =>
    `<a class="page-nav-link ${dir}" href="./${i.slug}.html"><span>${dir === 'prev' ? '上一页' : '下一页'}</span><strong>${escapeHtml(i.title)}</strong></a>`;
  return `<nav class="page-nav" aria-label="上一页 / 下一页">${prev ? link(prev, 'prev') : '<span></span>'}${next ? link(next, 'next') : ''}</nav>`;
}

function renderBreadcrumb(item) {
  if (item.slug === 'index') {
    return `<nav class="breadcrumb" aria-label="面包屑"><b>文档首页</b></nav>`;
  }
  return `<nav class="breadcrumb" aria-label="面包屑"><a href="./index.html">文档</a><span aria-hidden="true">/</span><span>${escapeHtml(item.group)}</span><span aria-hidden="true">/</span><b>${escapeHtml(item.title)}</b></nav>`;
}

function renderHomeHero() {
  return `<section class="doc-home-hero" aria-label="文档首页">
  <div class="home-eyebrow">OPEN SOURCE · GO · MIT</div>
  <h1>OpenTMD 文档</h1>
  <p>安装与配置、TUI / Headless / Daemon / WebUI、Provider、工具、会话、安全边界与架构设计。</p>
  <div class="home-actions">
    <a class="home-btn primary" href="./installation.html">快速开始</a>
    <a class="home-btn" href="./overview.html">架构概览</a>
    <button class="home-btn" type="button" data-open-search>搜索文档 Ctrl K</button>
    <a class="home-btn" href="${REPO_URL}" target="_blank" rel="noopener noreferrer">GitHub ↗</a>
  </div>
</section>`;
}

function jsonLd({ title, description, canonical, updated }) {
  const obj = {
    '@context': 'https://schema.org',
    '@type': 'TechArticle',
    headline: title,
    description,
    url: canonical,
    inLanguage: LANG,
    isPartOf: { '@type': 'WebSite', name: SITE_NAME, url: SITE_URL },
  };
  if (updated) obj.dateModified = updated;
  return JSON.stringify(obj).replace(/</g, '\\u003c');
}

function renderPage({ item, body, headings, description, updated, readingMinutes }) {
  const title = item.title;
  const isHome = item.slug === 'index';
  const canonical = `${SITE_URL}/zh/${item.slug}.html`;
  const desc = escapeAttr(description || `${title} — ${SITE_NAME} 文档`);
  const toc = renderToc(headings);
  const editUrl = `${REPO_URL}/edit/${BRANCH}/docs/${item.src}`;
  const issueUrl = `${REPO_URL}/issues/new?title=${encodeURIComponent(`[docs] ${title}`)}`;
  const articleBody = isHome ? body.replace(/<h1[^>]*>[\s\S]*?<\/h1>/, '') : body;
  const homeHero = isHome ? renderHomeHero() : '';
  const pageTitle = isHome ? `${SITE_NAME} 文档` : `${title} · ${SITE_NAME} 文档`;
  return `<!doctype html>
<html lang="${LANG}">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width,initial-scale=1">
<title>${escapeHtml(pageTitle)}</title>
<meta name="description" content="${desc}">
<meta name="robots" content="index,follow">
<meta name="author" content="${SITE_NAME} contributors">
<meta name="referrer" content="strict-origin-when-cross-origin">
<meta name="color-scheme" content="dark light">
<meta name="theme-color" media="(prefers-color-scheme: dark)" content="#0b0f14">
<meta name="theme-color" media="(prefers-color-scheme: light)" content="#f6f8fb">
<link rel="canonical" href="${canonical}">
<link rel="icon" href="../assets/favicon.svg" type="image/svg+xml">
<link rel="apple-touch-icon" href="../assets/favicon.png">
<link rel="sitemap" type="application/xml" href="/sitemap.xml">
<link rel="stylesheet" href="../assets/docs.css">
<meta property="og:type" content="article">
<meta property="og:site_name" content="${SITE_NAME}">
<meta property="og:title" content="${escapeAttr(pageTitle)}">
<meta property="og:description" content="${desc}">
<meta property="og:url" content="${canonical}">
<meta property="og:image" content="${SITE_URL}/assets/social-card.png">
<meta property="og:image:width" content="1200">
<meta property="og:image:height" content="630">
<meta property="og:locale" content="zh_CN">
<meta name="twitter:card" content="summary_large_image">
<meta name="twitter:title" content="${escapeAttr(pageTitle)}">
<meta name="twitter:description" content="${desc}">
<meta name="twitter:image" content="${SITE_URL}/assets/social-card.png">
<meta http-equiv="Content-Security-Policy" content="default-src 'self'; style-src 'self' 'unsafe-inline'; script-src 'self' 'unsafe-inline'; img-src 'self' data:; connect-src 'self'; font-src 'self'; frame-ancestors 'none'; base-uri 'self'">
<script>(function(){try{if(localStorage.getItem('opentmd_theme')==='light')document.documentElement.classList.add('light')}catch(e){}})();</script>
<script type="application/ld+json">${jsonLd({ title: pageTitle, description: decodeEntities(desc), canonical, updated })}</script>
</head>
<body data-page="${escapeAttr(item.slug)}">
<a class="skip-link" href="#doc-main">跳到正文</a>
<header class="dhdr">
  <a class="dhdr-logo" href="./index.html" aria-label="${SITE_NAME} 文档首页">
    <img class="dhdr-mark" src="../assets/favicon.svg" alt="" width="22" height="22">
    <span>${SITE_NAME}</span>
    <span class="dhdr-badge">DOCS</span>
  </a>
  <div class="dhdr-right">
    <button class="search-trigger" data-open-search aria-label="搜索文档">
      <span class="search-label">搜索文档…</span><span class="kbd">Ctrl K</span>
    </button>
    <button class="icon-btn" id="themeBtn" aria-label="切换主题">☾</button>
    <a class="dhdr-link" href="../index.html" aria-label="项目首页">首页</a>
    <a class="dhdr-link" href="${REPO_URL}" target="_blank" rel="noopener noreferrer">GitHub ↗</a>
    <button class="icon-btn sb-toggle" id="sbToggle" aria-label="打开目录" aria-controls="dside" aria-expanded="false">☰</button>
  </div>
</header>
<div class="dlayout${toc ? '' : ' no-toc'}">
  <div class="sidebar-backdrop" id="sbBackdrop" hidden></div>
  <aside class="dside" id="dside" aria-label="文档导航">
    <div class="dside-top"><span>文档</span><span class="dside-ver">v0.x</span></div>
    <nav>${renderSidebar(item.slug)}</nav>
    <div class="dside-foot">
      <a href="${REPO_URL}" target="_blank" rel="noopener noreferrer">GitHub</a>
      <a href="${REPO_URL}/issues" target="_blank" rel="noopener noreferrer">Issues</a>
      <a href="${REPO_URL}/blob/${BRANCH}/CHANGELOG.md" target="_blank" rel="noopener noreferrer">CHANGELOG</a>
    </div>
  </aside>
  <main class="dmain" id="doc-main">
    ${renderBreadcrumb(item)}
    <div class="doc-meta">
      <span>${escapeHtml(isHome ? '文档' : item.group)}</span>
      ${updated ? `<span>更新于 <time datetime="${escapeAttr(updated)}">${escapeHtml(updated)}</time></span>` : ''}
      <span>约 ${readingMinutes} 分钟阅读</span>
    </div>
    ${homeHero}
    <article class="prose-docs">${articleBody}</article>
    <div class="page-actions">
      <a href="${editUrl}" target="_blank" rel="noopener noreferrer">编辑此页 ↗</a>
      <a href="${issueUrl}" target="_blank" rel="noopener noreferrer">报告问题 ↗</a>
    </div>
    ${renderPrevNext(item)}
  </main>
  ${toc ? `<aside class="dtoc" aria-label="本页目录">${toc}</aside>` : ''}
</div>
<footer class="dfoot">
  <div class="dfoot-brand"><img src="../assets/favicon.svg" alt="" width="18" height="18"> ${SITE_NAME}</div>
  <div class="dfoot-links">
    <a href="./index.html">文档</a>
    <a href="${REPO_URL}" target="_blank" rel="noopener noreferrer">GitHub</a>
    <a href="${REPO_URL}/issues" target="_blank" rel="noopener noreferrer">问题反馈</a>
    <a href="${REPO_URL}/blob/${BRANCH}/CONTRIBUTING.md" target="_blank" rel="noopener noreferrer">贡献</a>
    <a href="${REPO_URL}/blob/${BRANCH}/SECURITY.md" target="_blank" rel="noopener noreferrer">安全</a>
    <a href="https://www.npmjs.com/package/@opentmd/cli" target="_blank" rel="noopener noreferrer">npm</a>
    <a href="${REPO_URL}/blob/${BRANCH}/LICENSE" target="_blank" rel="noopener noreferrer">MIT License</a>
  </div>
  <div class="dfoot-copy">© ${new Date().getFullYear()} ${SITE_NAME} contributors</div>
</footer>
<div class="search-modal" id="searchModal" role="dialog" aria-modal="true" aria-label="搜索文档" aria-hidden="true">
  <div class="search-modal-bg"></div>
  <div class="search-panel">
    <div class="search-box"><span aria-hidden="true">⌕</span><input id="searchInput" type="search" placeholder="搜索文档标题、正文…" autocomplete="off" aria-label="搜索文档"></div>
    <div id="searchResults" class="search-results" role="listbox" aria-live="polite"></div>
    <div class="search-hint"><span>↑↓ 选择</span><span>Enter 打开</span><span>Esc 关闭</span></div>
  </div>
</div>
<script src="../assets/docs.js" defer></script>
</body>
</html>`;
}

async function copyDir(src, dest) {
  await fs.mkdir(dest, { recursive: true });
  const entries = await fs.readdir(src, { withFileTypes: true });
  for (const e of entries) {
    const s = path.join(src, e.name);
    const d = path.join(dest, e.name);
    if (e.isDirectory()) await copyDir(s, d);
    else await fs.copyFile(s, d);
  }
}

async function writeText(rel, text) {
  const out = path.join(DIST, rel);
  await fs.mkdir(path.dirname(out), { recursive: true });
  await fs.writeFile(out, text);
}

async function buildLanding() {
  let tpl = await fs.readFile(path.join(__dirname, 'landing.html'), 'utf8');
  const replacements = {
    '{{SITE_NAME}}': SITE_NAME,
    '{{SITE_URL}}': SITE_URL,
    '{{REPO_URL}}': REPO_URL,
    '{{DOCS_URL}}': '/zh/index.html',
    '{{YEAR}}': String(new Date().getFullYear()),
    '{{DESCRIPTION}}': SITE_DESC,
  };
  for (const [k, v] of Object.entries(replacements)) tpl = tpl.split(k).join(v);
  await writeText('index.html', tpl);
}

async function build404() {
  const html = `<!doctype html>
<html lang="${LANG}"><head>
<meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1">
<title>404 · ${SITE_NAME}</title>
<meta name="robots" content="noindex">
<link rel="icon" href="/assets/favicon.svg" type="image/svg+xml">
<link rel="stylesheet" href="/assets/docs.css">
<script>(function(){try{if(localStorage.getItem('opentmd_theme')==='light')document.documentElement.classList.add('light')}catch(e){}})();</script>
</head><body class="err-page">
<main class="err-box">
  <img src="/assets/favicon.svg" alt="" width="56" height="56">
  <h1>404</h1>
  <p>页面不存在或已移动。</p>
  <div class="err-actions">
    <a class="btn-primary" href="/zh/index.html">返回文档</a>
    <a class="btn" href="/">项目首页</a>
  </div>
</main>
</body></html>`;
  await writeText('404.html', html);
}

async function buildSecurityTxt() {
  await writeText(
    '.well-known/security.txt',
    [
      'Contact: https://github.com/opentmd/opentmd-cli/security/advisories/new',
      'Expires: 2027-12-31T23:59:59.000Z',
      'Preferred-Languages: zh, en',
      `Canonical: ${SITE_URL}/.well-known/security.txt`,
      'Policy: https://github.com/opentmd/opentmd-cli/blob/master/SECURITY.md',
      '',
    ].join('\n'),
  );
}

async function buildRobotsSitemap(entries) {
  await writeText('robots.txt', `User-agent: *\nAllow: /\n\nSitemap: ${SITE_URL}/sitemap.xml\n`);
  const urls = [
    `<url><loc>${SITE_URL}/</loc></url>`,
    ...entries.map(
      (e) =>
        `<url><loc>${SITE_URL}/zh/${e.slug}.html</loc>${e.updated ? `<lastmod>${e.updated}</lastmod>` : ''}</url>`,
    ),
  ];
  await writeText(
    'sitemap.xml',
    `<?xml version="1.0" encoding="UTF-8"?>\n<urlset xmlns="http://www.sitemaps.org/schemas/sitemap/0.9">\n${urls.join('\n')}\n</urlset>\n`,
  );
}

const searchIndex = [];
const sitemapEntries = [];
const zhOut = path.join(DIST, 'zh');

await fs.rm(DIST, { recursive: true, force: true });
await fs.mkdir(zhOut, { recursive: true });
await copyDir(ASSETS, path.join(DIST, 'assets'));
await fs.copyFile(path.join(__dirname, 'CNAME'), path.join(DIST, 'CNAME'));
// Serve the installer from the canonical domain so the quickstart URL is short.
try {
  await fs.copyFile(path.join(REPO_ROOT, 'scripts', 'install.sh'), path.join(DIST, 'install.sh'));
} catch (err) {
  console.warn(`  ! install script not copied: ${err.message}`);
}

await buildLanding();
await build404();
await buildSecurityTxt();

for (const item of ITEMS) {
  const abs = path.join(DOCS_ROOT, item.src);
  const md = await fs.readFile(abs, 'utf8');
  const { html, headings } = mdToHtml(md, item.src);
  const text = plainText(html);
  const updated = gitLastUpdated(item.src) || (await fileDate(abs));
  const readingMinutes = Math.max(1, Math.round(text.length / 400));
  const description =
    item.description ||
    (text.length > 160 ? `${text.slice(0, 150).trim()}…` : text) ||
    `${item.title} — ${SITE_NAME} 文档`;

  const page = renderPage({
    item,
    body: html,
    headings,
    description,
    updated,
    readingMinutes,
  });
  await writeText(path.join('zh', `${item.slug}.html`), page);

  searchIndex.push({
    slug: item.slug,
    title: item.title,
    group: item.group,
    url: `./${item.slug}.html`,
    headings: headings.map((h) => h.text),
    body: text.slice(0, 1600),
  });
  sitemapEntries.push({ slug: item.slug, updated });
  console.log(`  ✓ zh/${item.slug}.html ← ${item.src}`);
}

for (const [rel, abs] of assetJobs) {
  try {
    const out = path.join(zhOut, rel);
    await fs.mkdir(path.dirname(out), { recursive: true });
    await fs.copyFile(abs, out);
  } catch (err) {
    console.warn(`  ! asset missing: ${rel} (${err.message})`);
  }
}

await fs.writeFile(
  path.join(DIST, 'search-index.zh.json'),
  JSON.stringify({ pages: searchIndex }, null, 0),
);
await buildRobotsSitemap(sitemapEntries);

console.log(`\nBuilt ${searchIndex.length} pages + landing → ${DIST}`);
