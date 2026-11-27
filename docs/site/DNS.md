# 自定义域名配置

OpenTMD 文档站点部署在 **GitHub Pages**，自定义域名：

- **主站（canonical）**: [www.opentmd.com](https://www.opentmd.com)
- **文档入口**: `https://www.opentmd.com/zh/index.html`
- **根域**: `opentmd.com` → 建议在 DNS/边缘层 **301 到 www**（不单独作为 Pages 自定义域）

构建产物由 `.github/workflows/pages.yml` 自动发布；`docs/site/CNAME` 必须是**单行** `www.opentmd.com`
（GitHub Pages 的 CNAME 文件只接受一个主机名）。

## 1. 启用 GitHub Pages

在仓库 **Settings → Pages**：

| 项 | 值 |
|----|-----|
| Source | **GitHub Actions** |
| Custom domain | `www.opentmd.com` |
| Enforce HTTPS | ✅ 启用 |

推送至 `master`/`main` 且 `docs/` 有变更时，workflow 自动构建并部署。

## 2. DNS 记录（域名注册商）

在 `opentmd.com` 的 DNS 控制台添加：

### www 子域（CNAME）

| 类型 | 主机 | 值 |
|------|------|-----|
| CNAME | `www` | `<org-or-user>.github.io` |

示例：若仓库为 `opentmd/opentmd-cli`，且 Pages 用户域为组织站，则 CNAME 指向组织 GitHub Pages 域名（以 GitHub Pages 设置页显示为准）。

### 根域 apex（推荐 301 到 www）

GitHub Pages 的自定义域只有一个主机名（本项目为 `www.opentmd.com`）。根域建议在
DNS/边缘层做永久重定向，例如：

- Cloudflare：`Redirect Rule`，`opentmd.com/*` → `https://www.opentmd.com/$1`（301）
- 域名注册商：URL Forwarding / 显式 301
- 支持 ALIAS/ANAME 的服务商：将 `@` 指向 `www.opentmd.com`

如果确实要以裸域作为主站，则需要反过来：`docs/site/CNAME` 改为 `opentmd.com`，
并在 Pages 设置自定义域为裸域，同时把 www 301 到裸域；**不要同时把两个主机名写进 CNAME 文件**。

> 仅把 apex A 记录指向 GitHub Pages 官方 IP、但 Pages 自定义域填写 www 时，apex 请求不一定能正确匹配站点；
> 因此本项目采用“www 主站 + apex 301”方案。GitHub Pages 官方 IP 参考：
> `185.199.108.153` / `185.199.109.153` / `185.199.110.153` / `185.199.111.153`。

## 3. 验证

DNS 传播后（通常 5–30 分钟，最长 48 小时）：

```bash
dig www.opentmd.com CNAME +short
dig opentmd.com A +short
curl -I https://www.opentmd.com/
```

浏览器访问：

- https://www.opentmd.com/ — 产品落地页
- https://www.opentmd.com/zh/index.html — 文档首页
- https://www.opentmd.com/sitemap.xml — sitemap
- https://www.opentmd.com/404.html — 404（GitHub Pages 自动使用）

## 4. 本地预览

```bash
cd docs/site
npm install
npm run build
npm run serve
# 打开 http://localhost:4173
```

## 5. 文件说明

| 文件 | 说明 |
|------|------|
| `docs/site/nav.json` | 站点元数据、侧边栏导航与 markdown 源映射 |
| `docs/site/build.mjs` | Markdown → HTML / sitemap / search index 构建脚本 |
| `docs/site/landing.html` | 产品落地页模板 |
| `docs/site/assets/` | 文档页/落地页 CSS、JS、favicon、social card |
| `docs/site/CNAME` | GitHub Pages 自定义域名（单行 `www.opentmd.com`） |
| `docs/site/dist/` | 构建输出（gitignore，由 CI 生成） |

构建产物还包括 `sitemap.xml`、`robots.txt`、`404.html`、`search-index.zh.json`、
`.well-known/security.txt` 与 `zh/*.html`。

修改 `docs/**/*.md` 后推送即可更新线上文档；无需手动提交 `dist/`。
