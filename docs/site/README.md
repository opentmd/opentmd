# OpenTMD 文档站点

GitHub Pages 静态站点：源文件为 `docs/**/*.md`，构建输出到 `dist/`。
零运行时依赖（仅构建期使用 `marked`），无外部 CDN、无分析脚本。

## 本地开发

```bash
cd docs/site
npm ci
npm run build
npm run serve   # http://localhost:4173
```

Node.js **18+**。

## 产出

| 文件 | 说明 |
|---|---|
| `dist/index.html` | 产品落地页（hero / 能力 / 快速开始 / 前端 / 页脚） |
| `dist/zh/*.html` | 文档页面（38 篇，按 `nav.json` 生成） |
| `dist/assets/` | CSS / JS / favicon / social card |
| `dist/search-index.zh.json` | 客户端搜索索引（标题、分组、正文、标题锚点） |
| `dist/sitemap.xml` | 全站 sitemap（含 lastmod） |
| `dist/robots.txt` | 允许抓取并指向 sitemap |
| `dist/404.html` | 品牌化 404 |
| `dist/install.sh` | 一键安装脚本（`https://www.opentmd.com/install.sh`） |
| `dist/.well-known/security.txt` | 安全联系与研究政策 |
| `dist/CNAME` | `www.opentmd.com`（单域名，GitHub Pages 要求一行） |

## 站点能力

- 文档页面：侧边栏、面包屑、本页目录、上一页/下一页、编辑此页/报告问题、
  更新时间、阅读时长、标题锚点、代码复制按钮、表格横向滚动
- 搜索：`⌘K` / `Ctrl+K` / `/` 打开；标题、分组、正文与标题锚点加权；
  结果摘要高亮；↑↓/Enter/Esc 键盘操作
- 主题：跟随系统并可手动切换，`localStorage` 记忆，首屏无闪烁
- 可访问性：skip link、`aria-*`、可见焦点、移动端目录抽屉与遮罩、
  `prefers-reduced-motion`、打印样式
- SEO：canonical、OG/Twitter card、JSON-LD、sitemap、robots、social card
- 安全：CSP meta、`rel="noopener noreferrer"`、无第三方脚本

## 目录

```
docs/site/
├── nav.json          # 站点元数据 + 导航/源文件映射
├── build.mjs         # Markdown → HTML / sitemap / search index
├── landing.html      # 落地页模板（{{SITE_NAME}} 等占位）
├── assets/
│   ├── docs.css / docs.js       # 文档页
│   ├── landing.css / landing.js # 落地页
│   ├── favicon.svg / favicon.png
│   └── social-card.png          # 1200×630 OG 图
├── CNAME
├── DNS.md
└── dist/             # 构建产物（不提交）
```

## 添加/修改文档

1. 在 `docs/` 下编辑或新增 markdown
2. 在 `nav.json` 的 `groups[].items` 注册 `slug`、`title`、`src`（可选 `description`）
3. 运行 `npm run build`
4. 提交前在仓库根执行：

```bash
./scripts/check-docs-links.sh   # 相对链接 + nav 完整性
```

未在 `nav.json` 注册的 markdown 链接会指向 GitHub 源文件；未注册的文档不会被构建。

## 部署

推送到 `master` / `main` 且 `docs/**` 变化时，`.github/workflows/pages.yml`：

1. `actions/configure-pages`
2. `npm ci && npm run build`
3. 校验关键产物存在
4. `upload-pages-artifact` + `deploy-pages`

工作流使用 `fetch-depth: 0`，页面“更新于”取 `git log -1 --format=%cs`。

自定义域名/DNS 见 [DNS.md](DNS.md)。
