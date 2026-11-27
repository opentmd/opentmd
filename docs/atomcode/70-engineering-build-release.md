# AtomCode 工程化：构建、门禁、CI、评测与发布

## 概述

本文梳理 AtomCode（Rust workspace，当前版本 **v5.2.8**，2026-11-20 发布）的工程化体系：

- 编译配置：Cargo profile、`.cargo/config.toml`、`.config/nextest.toml`
- 门禁：`gates/` 下的 shell 门禁脚本
- CI：`.github/workflows/check.yml`、`.github/workflows/build.yml`
- 脚本：`scripts/` 下的发布、安装、测试和探针脚本
- 更新与分发：自更新清单 `latest.json`、`crates/atomcode-updater`，以及 install.sh/ps1、npm、Homebrew、Docker、VSIX、JetBrains、文档站等渠道
- 数据与评测：`data/model-cards.json`、`evals/`、`examples/`
- 规则与历史：`AGENTS.md` 中的开发约束，`CHANGELOG.md` 中的版本演进

整体特点：

- **门禁用 shell 脚本实现棘轮（ratchet）**，每个门禁配有负向对照（`*.spec.sh`、`tui-negative.sh`），证明门禁确实能失败。
- **CI 分阻塞和报告两级**：编译、格式化、WebUI 单测和类型检查阻塞合并；nextest、clippy、doctest、e2e 只报告。
- **发布以体积为优先**：opt-level z、LTO、单 codegen unit、strip、panic=abort。包体报告是建议性的，不阻塞。
- **自更新**：下载后校验 sha256，用三步交换替换可执行文件，并支持回滚和延迟应用。
- **托管平台是 AtomGit/GitCode**，不是 GitHub：Release 由 GitCode API 创建，清单来自 `raw.atomgit.com`。

所有内容来自只读阅读，引用路径均相对 `/home/jiahua/Desktop/ETC/atomcode`。

---

## 1. 职责与定位

| 领域 | 主要位置 | 作用 |
|---|---|---|
| 编译配置 | `Cargo.toml` `[profile.*]`、`.cargo/config.toml`、`.config/nextest.toml` | 编译速度与产物体积的取舍；交叉编译链接器；测试并发 |
| 架构门禁 | `gates/*.sh` | 依赖方向、产品目录字面量、TUI 分层与 i18n、测试数量棘轮 |
| CI | `.github/workflows/check.yml`、`build.yml`、`create_tag_release.py` | PR 检查；打 tag 后多平台构建并发布到 GitCode |
| 本地发布 | `scripts/release.sh`、`release-daemon.sh`、`*-release-*.sh`、`sign-macos.sh` | 本机交叉编译、签名、生成 checksums 和 latest.json |
| 安装与更新 | `scripts/install.sh`、`install.ps1`、`uninstall.*`、`crates/atomcode-updater` | 首次安装、`/upgrade`、回滚、延迟升级 |
| 分发渠道 | `packages/npm`、`packages/homebrew`、`docker/`、`extensions/*`、`site/` | npm 平台包、Homebrew cask、NAS 容器、IDE 插件、文档站 |
| 数据 | `data/model-cards.json` | 模型卡（基准与来源） |
| 评测 | `evals/` | 模型对比评测、设计收敛实验、会话连续性探针 |
| 示例 | `examples/hooks/` | Hooks 配置示例 |
| 规则 | `AGENTS.md`、`CHANGELOG.md` | 开发约束、版本历史（编译进二进制供 `/changelog` 显示） |

---

## 2. 依赖图位置

工程化层不属于运行时的依赖图，但它**约束**依赖图：`gates/layers.sh` 检查各 crate `Cargo.toml` 的直接依赖边，保证依赖只沿规定方向流动（详见 §4）。

```
            ┌──────────── gates/layers.sh 检查 ────────────┐
            ▼                                              │
kernel / plexus (机制层，零 atomcode 依赖)                    │
   ▲                                                       │
host-api (只依赖 kernel)                                     │
   ▲                                                       │
coding (不得依赖 host-api / tui / atomcode)                   │
   ▲                                                       │
tui (不得依赖 coding / atomcode)                              │
   ▲                                                       │
atomcode (cli 主程序，组装一切) ◀── updater / daemon / config ──┘
```

构建产物：

- `atomcode`：CLI 和 TUI 主程序，内嵌 daemon、webui。
- `atomcode-daemon`：独立 daemon，给 VSIX、Docker 和 JetBrains 使用。

---

## 3. 编译配置

### 3.1 Profile

根 `Cargo.toml` 的 profile 要点：

| Profile | 关键设置 | 说明 |
|---|---|---|
| `release` | `opt-level = "z"`、`lto = true`（fat）、`codegen-units = 1`、`strip = true`、`panic = "abort"` | 体积优先。`docs/package-size.md` 记录的 macOS arm64 CLI 约 40.9 MB，其中 tree-sitter 解析器约占 22 MiB |
| `dev` | `debug = "line-tables-only"`；依赖 `debug = 0` | AGENTS.md 规定：不要给 build-override 设 opt-level 3；依赖不带调试信息，以加快编译、减小 target 目录 |
| `ci`（nextest profile，不是 Cargo profile） | 见 §3.3 | |

> 某些 crate（如 tree-sitter 相关）是否另有 per-package opt-level 覆盖：待确认。

### 3.2 `.cargo/config.toml`

- `[build] incremental = false`：关闭增量编译，减小 target 目录，避免 CI 缓存膨胀。
- musl 目标（`x86_64-unknown-linux-musl`、`aarch64-unknown-linux-musl`）指定 musl.cc 交叉链接器。
- MSVC 目标使用 `+crt-static` 静态链接 CRT，免去用户安装 VC 运行库。
- 环境变量 `TREE_SITTER_HIDE_SYMBOLS`：隐藏 tree-sitter 的 C 符号，避免多个语法库链接时符号冲突。

### 3.3 nextest（`.config/nextest.toml`）

- `default` profile：6 个测试线程。
- `ci` profile：失败重试 1 次。
- 采用 nextest 的原因（check.yml 注释）：每个测试一个进程，彼此隔离。同样的 kernel 305 个测试，`cargo test` 用了 570 秒，nextest 只用 0.64 秒；前者的慢来自测试之间共享进程造成的锁与全局状态争用。
- 测试套件中约有 94 处启动 git 子进程、27 处读取 HOME、24 处绑定端口，这些外部依赖是 workspace 全量测试不稳定的主要来源。因此 AGENTS.md 要求本地用 `cargo nextest run -p <crate>`，避免 `--workspace`。

---

## 4. 门禁（`gates/`）

门禁全部是 bash 脚本，多数采用**棘轮**：记录一个基线数字，只允许变好，不允许变差。

| 脚本 | 行数 | 检查内容 | 基线 / 规则 |
|---|---:|---|---|
| `compile.sh` | 164 | 所有 crate 的测试目标都能编译，包括 feature-gated 的 | 起因：2026-09-23 的事故中，带 feature 的测试长期没编译、悄悄坏掉。合并前必须跑 |
| `layers.sh` | 137 | 解析各 `Cargo.toml` 的直接依赖边，检查方向 | 机制 crate（kernel、plexus）零 atomcode 依赖；harness 的历史欠债基线为 5（只降不升）；vocabulary 叶子零依赖；tui 不依赖 coding/atomcode；coding 不依赖 host-api/tui/atomcode；host-api 只依赖 kernel |
| `product-dir.sh` | 70 | 库代码中出现 `.atomcode` 字面量的次数 | 基线 0。产品目录必须由 host 注入（`ProductDirs`），以便 longcode 等 fork 换品牌 |
| `tui-i18n.sh` | 159 | TUI 中硬编码的中日韩字符串；同一文案重复出现 | `hardcoded_cjk=3`、`said_twice=0` |
| `tui-layers.sh` | 129 | TUI 视图层直接探测操作系统、直接写颜色值、直接写字形字面量 | `os_probes=0`、`raw_colours=0`、`literal_glyphs=16` |
| `tui-string-slice.sh` | 38 | 按字节切片字符串 | 每处必须带注释说明为什么安全（防止切断 UTF-8 多字节字符） |
| `tui-test-count.sh` | 53 | TUI 判据测试数量 | 只能增加，基线 1976 |
| `tui.sh` | 101 | 用 nextest 跑 tui lib、tests 和 harness | 硬超时 `TUI_GATE_TIMEOUT`（默认 300 秒），超时视为失败；`--fast` 只跑快速子集；`--bless` 更新基线 |
| `tui-negative.sh` | 46 | 负向对照 | 故意构造违规输入，证明各门禁确实会失败 |
| `*.spec.sh` | — | 各门禁的自测 | 在 mktemp 临时目录中构造 fixture |
| `differential.baseline` | — | `crates/atomcode-coding/tests/golden/differential/` 的金样差分 | 棘轮 |

设计取舍：

- 门禁用 grep、awk 和 Cargo.toml 解析实现，不引入额外工具，任何开发机都能跑。
- 棘轮允许存量欠债存在，但禁止新增。修复欠债后下调基线即可，无需一次清零。
- 负向对照防止门禁因为正则写错而“永远通过”。

---

## 5. CI

### 5.1 `check.yml`（PR、push 到 main 或 `release/**`、手动触发）

| Job | 运行环境 | 步骤 | 是否阻塞 |
|---|---|---|---|
| `gate` | ubuntu | `cargo check --workspace --all-targets` | **阻塞**。起因：v5.0.9 时 `ToolMiddleware::after` 签名改动后测试代码没跟上 |
| | | 安装 nextest，运行 `cargo nextest run --workspace --profile ci` | report-only（`continue-on-error`）。本地记录 5711 个测试通过 |
| | | `cargo test --doc` | report-only |
| `webui` | ubuntu + Node | `npm ci` → `npm test` → `typecheck` → `build` → Playwright chromium → `test:mobile-model-collapse` | 单测和类型检查**阻塞**；e2e report-only |
| `lint` | ubuntu | `cargo fmt --all --check` | **阻塞**（此前清理了 93 个文件、407 处差异） |
| | | `cargo clippy` | report-only（约 598 条警告，其中 291 条在 tuix） |
| `windows-path-encoding` | windows-latest | capabilities 的 Windows 测试；vendor crossterm 的 `windows_alt_unicode`；tui 的 `windows_paste`；`scripts/probe-windows-path-encoding.ps1` | 对应 `docs/troubleshooting/windows-*.md` 中的问题 |

### 5.2 `build.yml`（推送 `v*` tag 或手动触发）

```mermaid
flowchart LR
  T[push tag v*] --> H[写 /etc/hosts<br/>api/file.atomgit.com, gitcode.com → 159.138.147.37]
  H --> W[npm ci && npm run build --prefix webui]
  W --> M{矩阵}
  M --> D1[aarch64-apple-darwin]
  M --> D2[x86_64-apple-darwin]
  M --> L1[x86_64-unknown-linux-musl]
  M --> L2[aarch64-unknown-linux-musl<br/>musl.cc 交叉工具链]
  M --> W1[x86_64-pc-windows-msvc]
  M --> W2[aarch64-pc-windows-msvc]
  D1 & D2 & L1 & L2 & W1 & W2 --> S[strip → 包体报告<br/>report-package-size.py --baseline latest.json]
  S --> A[上传 package-size artifact]
  S --> R[create_tag_release.py<br/>GitCode API v5 releases + upload_url<br/>secret ACCESS_TOKEN]
  T --> P[distro-pm-check:<br/>cargo build -p atomcode --features distro-pm<br/>+ updater 测试]
```

- 写 `/etc/hosts` 是为了让 GitHub runner 能稳定访问 AtomGit/GitCode 的 API 和文件服务（绕开 DNS 问题）。IP 是硬编码的，变更后需要同步修改。
- `create_tag_release.py` 调用 `https://api.gitcode.com/api/v5/repos/{owner}/{repo}/releases` 创建 Release，再通过返回的 upload_url 上传各平台二进制。
- `report-package-size.spec.py` 是包体报告脚本自身的测试；报告以 `latest.json` 中上一版本的 size 作为基线，超过 5% 或 1 MiB 时给出警告，只是建议，不阻塞。
- `distro-pm` 是给 HarmonyBrew 等发行版包管理器用的 feature：启用后自更新被禁用，提示用户用包管理器升级。

---

## 6. 脚本（`scripts/`）

| 脚本 | 行数 | 用途 |
|---|---:|---|
| `release.sh` | 268 | 本地完整发布，默认 `-p atomcode`，见 §7 |
| `release-daemon.sh` | 147 | 只构建 daemon，供 VSIX 打包。缺少交叉编译器时立即失败 |
| `macos-release-linux.sh` / `macos-release-windows.sh` | — | 在 macOS 上交叉编译 Linux 和 Windows 版本 |
| `linux-release-linux.sh` | — | 在 Linux 上构建 Linux 版本 |
| `sign-macos.sh` | — | macOS codesign。只签 atomcode CLI，不签 daemon；`ATOMCODE_SKIP_SIGN=1` 跳过 |
| `install.sh` | 241 | Unix 安装脚本，见 §8.1 |
| `install.ps1` / `uninstall.sh` / `uninstall.ps1` | — | Windows 安装与卸载 |
| `setup.sh` | — | 开发环境准备（`--release`、`--cross` 安装交叉工具链） |
| `test-all.sh` | — | 旧式 `cargo test --workspace`，写出 `test-report.md`；`smoke-test-all.sh` 测它自己 |
| `test-headless.sh` | — | headless 模式冒烟 |
| `bench.sh` / `bench.spec.sh` | — | 基准测试（report-only）及其自测 |
| `acp_smoke.py` | — | ACP 协议冒烟测试 |
| `telemetry-parity.py` | 736 | 校验新旧引擎的遥测事件是否一致（架构迁移期使用） |
| `analyze_datalogs.py` | — | 分析数据日志 |
| `export-model-cards.mjs` | — | 从 whatmodel 导出 `data/model-cards.json` |
| `huaweicloud-*.mjs` | — | 华为云相关（Provider 或部署）工具，见 `docs/huaweicloud*.md` |
| `resume-probe.sh` | — | 会话恢复探针 |
| `probe-windows-path-encoding.ps1` | — | Windows 路径编码探针（CI 使用） |
| `gen_mascot.py` | — | 生成吉祥物图案 |

---

## 7. 发布流程（`scripts/release.sh`）

```
前置检查: webui/dist/index.html 存在（否则提示先 npm run build）
  │
  ├─ [1/6] aarch64-apple-darwin
  ├─ [2/6] x86_64-apple-darwin
  ├─ [3/6] x86_64-unknown-linux-musl
  ├─ [4/6] aarch64-unknown-linux-musl
  ├─ [5/6] x86_64-pc-windows-gnu
  └─ [6/6] aarch64-pc-windows-gnu     （本地用 gnu，CI 用 msvc）
         │  每步同时复制 atomcode-daemon
         ▼
  sign-macos.sh（仅 CLI）
         ▼
  shasum -a 256 → dist/<ver>/checksums.txt
         ▼
  report-package-size（在替换 latest.json 之前，以旧版本为基线）
         ▼
  生成 latest.json { version, released_at, binaries{ target: {sha256, size} } }
  （包含 ohos-arm64，鸿蒙版本单独构建）
```

注意：

- 本地 `release.sh` 构建 windows-gnu，CI 的 `build.yml` 构建 windows-msvc，两个渠道产物的 ABI 不同。最终发布哪一个：待确认。
- `latest.json` 在 main 分支上更新。某个 git tag 处 checkout 出来的 `latest.json` 描述的是**上一个版本**，因为发布后才提交新的清单。

### 7.1 `latest.json`（仓库根目录）

```json
{
  "version": "5.2.8",
  "released_at": "2026-11-20…",
  "binaries": {
    "darwin-arm64":  { "sha256": "…", "size": ~42.8MB },
    "darwin-x64":    { … },
    "linux-arm64":   { … },
    "linux-x64":     { "size": ~53.7MB },
    "ohos-arm64":    { … },
    "windows-x64":   { … }
  }
}
```

**发现**：清单只列了 6 个目标，**没有 `windows-arm64`**，但 CI 会构建 aarch64-pc-windows-msvc，updater 的 `target_tag` 也能识别 windows-arm64。因此 Windows ARM 用户运行 `/upgrade` 时可能找不到对应条目（待确认是否有意为之）。

---

## 8. 安装、更新与分发渠道

### 8.1 `install.sh`

1. 检测 OS：Darwin、Linux、HarmonyOS（ohos）、MSYS；检测架构：arm64、x64。
2. 安装前缀：可写时用 `/usr/local/bin`，否则用 `~/.local/bin`。
3. `--invite <code>`：记录邀请码（推荐计划，对应 `site/referral.html`）。
4. 获取版本：先请求 AtomGit API 的 `releases/latest`，失败时回退到 raw `latest.json`；版本 tag 用正则校验，防止注入。
5. 下载 `REPO_BASE/<ver>/atomcode-<ver>-<os>-<arch>`。如果响应是 HTML（例如被网关拦截），直接报错。
6. **没有校验 sha256**（待确认）。相比之下，updater 会校验。
7. 脚本头注释要求它与 `uninstall.sh` 和 `crates/atomcode-cli/src/uninstall/paths.rs` 保持同步。

### 8.2 自更新（`crates/atomcode-updater/src/lib.rs`，2732 行）

```
/upgrade
  ├─ is_package_managed()? (feature distro-pm) → PACKAGE_MANAGED，提示用包管理器
  ├─ GET manifest (latest.json)  User-Agent: "atomcode/<ver>"（小写）
  ├─ 版本相同 → ALREADY_LATEST
  ├─ detect_target()：ohos 在编译期固定；target_tag 映射 windows-arm64 等
  ├─ 检查安装目录可写
  ├─ 下载到同目录临时文件（最多重试 5 次）
  ├─ 校验 size + sha256
  └─ 三步交换：
       exe → exe.atomcode.rolling
       new → exe
       rolling → exe.bak
/upgrade rollback：交换 exe 与 .bak
```

- 使用小写 User-Agent 的原因：网关过滤规则会拦截首字母大写的 `AtomCode`（源码注释）。
- **延迟升级**：可执行文件正在被占用（典型是 Windows）时，`prepare_deferred_upgrade` 把新版本暂存到 `~/.atomcode/staged/`，并写入 `pending.json`：

  ```rust
  PendingUpgrade { version, staged_path, sha256, size, created_at, attempts }
  ```

  下次启动时应用，最多尝试 `MAX_APPLY_ATTEMPTS = 3` 次，超过后放弃，避免反复失败。
- 端点（`crates/atomcode-config/src/endpoints.rs:68-80`），可以用环境变量覆盖：

| 常量 | 默认值 | 覆盖变量 |
|---|---|---|
| 更新清单 | `https://raw.atomgit.com/atomgit_atomcode/atomcode/raw/main/latest.json` | `ATOMCODE_UPDATE_MANIFEST_URL` |
| 下载基址 | `https://atomgit.com/atomgit_atomcode/atomcode/releases/download` | `ATOMCODE_UPDATE_DOWNLOAD_BASE` |
| 平台 | `https://acs.atomgit.com` | — |
| CodingPlan | `https://api.gitcode.com/api/v5` | — |
| 默认 LLM | `https://llm-api.atomgit.com/v1` | — |
| Relay | `https://relay-atomcode.atomgit.com` | — |
| 插件与技能市场 | `atomcode-plugins-official.git`、`atomcode-skills.git` | — |

- `distribution.rs` 中的分发常量：
  - `DAEMON_PORT = 13456`、`WEBUI_PORT = 13457`、`APP_PORT = 13458`
  - `PROCESS_NAMES = [atomcode, atomcode-daemon]`（卸载或升级时查找进程用）
  - `WINDOWS_INSTALL_DIR = "AtomCode"`
  - `RELEASE_ASSET_PREFIX = "atomcode"`

  fork 只需修改这一个文件即可换品牌。

### 8.3 其他渠道

| 渠道 | 位置 | 说明 |
|---|---|---|
| npm | `packages/npm` | 主包 `@atomgit.com/atomcode`（5.2.8，Node ≥18）。shim `bin/atomcode.js` 按平台解析 `@atomgit.com/atomcode-{darwin-arm64,darwin-x64,linux-arm64,linux-x64,win32-x64,ohos-arm64}`。`build_npm_package.sh` 下载 Release 二进制，为每个平台生成带 `os`/`cpu` 字段的 package.json，然后 `npm publish`。这与 esbuild、biome 的做法相同 |
| Homebrew | `packages/homebrew` | `package-tar-gz.sh` 打包 tar.gz 供 cask 使用。环境变量 `ATOMGIT_TOKEN`、`OWNER`、`REF`、`VERSION` |
| HarmonyBrew | feature `distro-pm` | 禁用自更新 |
| Docker | `docker/Dockerfile-Daemon` | debian bookworm-slim，使用阿里云镜像源；非 root 用户；按 `TARGETARCH` 复制 `dist/v*/atomcode-daemon-*-linux-*`；`EXPOSE 13456`；入口 `atomcode-daemon` |
| | `Dockerfile-Daemon-Tosslib` | 华为 SWR 基础镜像变体 |
| | `Dockerfile-TUI` | 容器内运行 TUI |
| | `docker-compose.yml` | 面向 NAS，配合 GitCode App `/app` 使用。默认只绑定 127.0.0.1，`BIND_ADDR` 可覆盖；注释警告默认无鉴权 |
| | `build-multiarch.sh`、`config-example.toml` | 多架构 buildx 构建；配置示例 |
| VS Code | `extensions/vscode` | VSIX 内含平台 daemon（由 `release-daemon.sh` 构建），见 60-ide-extensions.md |
| JetBrains | `extensions/jetbrains` | Gradle 插件，见 60-ide-extensions.md |
| 文档站 | `site/` | 静态 HTML（zh、en 各 21 页）+ tailwind，见 §11 |

---

## 9. 数据：`data/model-cards.json`

- 顶层键：`schema_version`、`upstream`、`attribution`、`benchmarks`、`task_definitions`、`sources`、`models`、`no_public_evaluation_models`、`wire_model_bindings`、`matching_policy`。
- 包含 12 个模型，由 `scripts/export-model-cards.mjs` 从上游 whatmodel 导出，并保留来源和署名。
- `wire_model_bindings` 和 `matching_policy` 描述如何把 Provider 返回的 wire 模型名（例如带日期后缀的名称）匹配到卡片。
- `no_public_evaluation_models` 列出没有公开评测的模型，避免 UI 显示空卡片时让人误解。
- 消费方：
  - `crates/atomcode-capabilities/src/model_cards.rs`
  - TUI：`/model` 后按 F2
  - WebUI：`ModelCardDialog`
  - daemon：`/model-cards`

---

## 10. 评测（`evals/`）与示例（`examples/`）

### 10.1 `evals/deepseek-v4-flash`

对同一个模型（deepseek-v4-flash）比较两个 Provider（AtomGit 与火山引擎）的表现：

- 通过 headless 模式运行：`atomcode -p … --ephemeral --output-format jsonl`。
- 由 Codex 担任评审（judge）。
- 命令：`eval.py prepare / run / judge / report`。
- 用例：`agent-cases.json`（agent 任务）、`model-cases.json`（纯模型能力），以及一个 agent fixture 仓库。

### 10.2 `evals/design-convergence`

2026-10-26/27 的一批实验报告，用来检验“设计事实漂移”，即文档宣称的行为是否仍与实现一致。报告包括 ABLATION、CROSS-AGENTS、DIFF-REVIEW、MINIMAL-EDITS、REFERENCE-TAIL、REPRODUCTION、FINAL-VERIFIER、NATIVE-COMPACT 等。

- CROSS-AGENTS 用同一个模型比较 Codex、OpenCode、OMP、deepseek-harness 和 AtomCode。
- 结论多为“不改生产代码”。例如 FINAL-VERIFIER 实验后，**验证器不会自动应用**，只作为可选项。

### 10.3 其他

- `evals/automation/session_continuity_probe.py`：会话连续性探针，用于检验长时间自动化任务中会话是否中断。
- `examples/hooks/`：
  - `hooks.toml`：触发点 `post_tool`、`post_turn`，`script_type = "shell"`，`timeout_secs`。
  - 脚本 `log_tool_calls.sh`、`auto_commit.sh`、`code_review.sh`。
  - 注意示例是 TOML，而 OpenTMD 使用 `hooks.json`。

---

## 11. 文档站（`site/`）

- 纯静态 HTML：`site/docs/zh/*.html`、`site/docs/en/*.html` 各 21 页，覆盖 approvals、basic-usage、configuration、faq、getting-started、headless-daemon、index、interactive-questions、keybindings、login、mcp、memory、plugins、project-instructions、sessions、skills、slash-commands、subagents、tools、webui、webui-remote-access。
- 根目录有 `index.html`（落地页）和 `referral.html`（邀请计划）。
- `package.json`：tailwind 生成 CSS；`build-search-index.mjs` 生成站内搜索索引；`export-pdf.mjs` 用 puppeteer 导出 PDF 手册。
- 注：`01-overview.md` 中把它描述为 VitePress，实际是静态 HTML 加 tailwind，应以本文为准。

---

## 12. 开发约束摘要（`AGENTS.md`，155 行）

### 12.1 架构事实

- 运行时主链为 CodingRuntime；旧的 core 引擎已退役。
- 会话日志是权威数据源（ADR 0024），恢复会话等于重放日志。
- 自我认知通过 `describe_self` 工具查询（ADR 0009），不写在 prompt 里。
- 凭据永远不写进行配置（row config）。
- 产品目录由 host 注入，库代码不得硬编码 `.atomcode`（`gates/product-dir.sh`）。

### 12.2 运行时生命周期不变量

- 会话切换是可等待的事务：候选 runtime 构建成功后才中断旧的；catalog 写入是提交点（ADR 0001）。
- 旧 generation 的迟到事件不得污染替换后的 runtime。
- 每个被接受的回合恰好一个终结事件（ADR 0021）。

### 12.3 遗留兼容与退役

- core legacy `AgentClient/AgentCommand/AgentEvent`、v1 engine 和 `atomcode-bridge` 已经退役（`AGENTS.md:37`）。禁止重新引入 bridge、双 endpoint、v1/v2 选择开关或 core driver fallback。
- 退役采用四态判定（`AGENTS.md:90-99`）：
  1. 逻辑已实现；
  2. 消费者已切换；
  3. legacy fallback 仍保留；
  4. legacy 接口面已退役。

  只有第 4 态才能称为“已退役”。旧格式仍能通过单向 importer 读取时，必须明确报告 importer 仍保留。
- 退役任务的报告必须包含：验证基线、达到的状态、实际删除项、仍保留的 surface、测试结果和唯一的下一步（`AGENTS.md:154`）。

### 12.4 验证与交付

| 规则 | 说明 |
|---|---|
| 合并前跑 `bash gates/compile.sh` | 确保所有测试目标可编译 |
| 测试用 `cargo nextest run -p <crate>` | 避免 `--workspace` 带来的不稳定和耗时 |
| doctest 用 `cargo test --doc -p <crate>` | nextest 不跑 doctest |
| `cargo fmt --all --check` 必须返回 0 | CI 阻塞 |
| Cargo.lock 中不得出现 hkdf、hmac、zeroize_derive | 这些由私有加密覆盖层提供。**不要用 `cargo update` 修复**，否则会把公开版本拉进来 |
| 异步测试用 `#[tokio::test(start_paused = true)]` | 时间可控，避免依赖真实 sleep |
| profile 规则 | 不给 build-override 设 opt 3；依赖 debug=0；dev 用 line-tables-only |
| 改动前检查 | 先确认所改模块属于哪一层、是否违反依赖方向、是否需要更新 ADR 或文档 |

---

## 13. 版本演进（`CHANGELOG.md`）

`CHANGELOG.md` 共 37 个版本，从 v4.22.3（2026-05-18）到 v5.2.8（2026-11-20），另有英文版 `CHANGELOG.en.md`。它被编译进二进制，供 `/changelog` 显示。每个版本有“概览”“更新内容”“Issues”三节。

| 版本 | 日期 | 主要内容 |
|---|---|---|
| v4.22.3 | 2026-05-18 | `/bg` 后台会话 |
| v4.25.0 | — | `!` 直接执行 shell；`/effort` 推理强度 |
| v4.26.0 | — | 子代理委派；`/loop`；`/app`（GitCode App 远程）；todo；WebUI 斜杠命令 |
| v5.0.0 | 07-17 | 四种模式 plan/build/auto/accept-edits；只读工具并行；`/usage`；插件市场；`/init` 生成 AGENTS.md |
| v5.0.9 | 08-27 | 外部子代理（Codex、Claude Code）；`/review deep`；xhigh 推理档；ACP v2 |
| v5.1.0（v5.2.1） | 09-18 | OpenAI Responses API；OpenRouter；代码回退（rewind）；`/worklog` |
| v5.2.2（v5.2.0） | 10-10 | **架构重写**：分层 runtime、事件日志会话；新的全屏 TUI 成为默认（`--classic` 回到旧版）；设置面板；`/background`、`/changelog`、`/worktree`、`/diff` |
| v5.2.3 | — | 网络中断恢复 |
| v5.2.4 | — | 运行时切换会话；MCP 懒加载；IDE language bridge；移动端 WebUI；自定义请求头 |
| v5.2.5 | — | 压缩修复；自动化任务；默认模式 |
| v5.2.6 | — | 崩溃恢复；任务规格保留（ADR 0029）；推理重复检测；WebUI Workbench；模型卡 |
| v5.2.7 | — | MCP 会话暂停（ADR 0031）；历史懒加载 |
| v5.2.8 | 11-20 | `atomcode import` / `/import`（从 Claude Code、Codex、OpenCode 导入）；`git_status` 工具；视觉预处理器；托管网页搜索；按厂商选择协议；修复 Windows 上 LSP 诊断 |

> 括号中的版本号说明：CHANGELOG 中存在版本号与标题不完全对应的情况（例如 v5.1.0 一节对应的发布号是 5.2.1），具体对应关系待确认。

演进趋势：

1. **从功能堆叠到架构收敛**：v4.x 到 v5.0 主要加功能；2026-09 开始按 ADR 0011–0024 重写，v5.2.x 进入稳定化（恢复、懒加载、崩溃恢复）。
2. **多前端同步**：WebUI、IDE、TUI、`/app` 共享 daemon 的 `/live` 流。
3. **生态互通**：ACP、外部子代理、从其他工具导入会话。

---

## 14. 错误处理与失败语义

| 场景 | 行为 |
|---|---|
| 门禁超出基线 | 脚本以非 0 退出，输出当前计数与基线 |
| `tui.sh` 超时 | 视为失败（防止挂起的测试被当作通过） |
| CI report-only 步骤失败 | 不阻塞，但在 summary 中可见 |
| 包体增长超过阈值 | 只警告 |
| release.sh 缺少 webui dist | 立即退出并提示先构建 |
| release-daemon.sh 缺少交叉编译器 | 立即失败（fail fast） |
| install.sh 收到 HTML | 报错退出，不写入可执行文件 |
| updater 校验失败 | 删除临时文件，原可执行文件不变 |
| updater 交换中途失败 | 依靠 `.atomcode.rolling` 和 `.bak` 恢复（具体恢复路径待确认） |
| 延迟升级连续失败 3 次 | 放弃并清理 staged 目录 |
| 包管理器安装 | 返回 `PACKAGE_MANAGED`，不自更新 |

---

## 15. 陷阱与注意事项

1. **latest.json 缺少 windows-arm64**：见 §7.1。
2. **install.sh 不校验 sha256**：首次安装的完整性只靠 HTTPS。
3. **本地发布用 windows-gnu，CI 用 msvc**：两条发布路径的产物不一致。
4. **tag 处的 latest.json 是上一版本**：用 tag checkout 做差异对比时容易误解。
5. **CI 硬编码 hosts IP**：AtomGit/GitCode 迁移 IP 后发布会失败。
6. **nextest 在 CI 只报告**：测试回归不会阻塞合并，依赖开发者本地跑 `-p`。
7. **clippy 欠债很大**（598 条），集中在即将退役的 tuix。
8. **私有加密覆盖层**：Cargo.lock 有特殊约束，外部贡献者运行 `cargo update` 会破坏它。
9. **webui/README 与 .gitignore 不一致**：见 61-webui.md。
10. **01-overview 把 site 写成 VitePress**：实际是静态 HTML。

---

## 16. 对 OpenTMD（Go）可借鉴之处

OpenTMD 当前使用 `scripts/build.sh`（CGO_ENABLED=0、-trimpath、`-X main.Version`），CI 在 Go 1.22 和 1.23 上跑 `go mod tidy`、`go build`、`go test -count=1`，以及 golangci-lint。可以借鉴：

1. **棘轮门禁加负向对照**：
   - 写一个 `gates/layers.sh`，用 `go list -deps -f` 检查 `internal/*` 的依赖方向。例如 `tui` 不得被 `agent` 依赖；`llm` 是叶子；`tool` 不依赖 `tui`。
   - `gates/product-dir.sh`：统计库代码中 `.opentmd` 字面量，强制集中在 `config` 包。
   - 每个门禁配一个 `*.spec.sh` 构造违规样例，证明它能失败。
2. **分级 CI**：`go vet`、`gofmt -l`、`go build` 阻塞；耗时或不稳定的测试先 report-only；只读 Windows 测试单独一个 job（路径编码、粘贴）。
3. **发布清单与自更新**：
   - 生成 `latest.json {version, released_at, binaries{target:{sha256,size}}}`，并确保**所有 CI 构建的目标都出现在清单中**（不要重蹈缺少 windows-arm64 的覆辙）。
   - `opentmd upgrade`：下载到同目录临时文件，校验 sha256，然后 rename 三步交换并保留 `.bak`，支持 `rollback`。Windows 上文件被占用时走延迟升级（staged 加 pending.json 加最大尝试次数）。
   - 清单和下载地址可以用环境变量覆盖，方便内网镜像。
4. **install.sh 要校验 sha256**（补上 AtomCode 的缺口），拒绝 HTML 响应，并用正则校验版本号。
5. **包体报告**：发布时把各目标的 size 与上一版对比，超过 5% 或 1 MiB 时警告。Go 可以配合 `-ldflags="-s -w"` 和按需引入 tree-sitter 语法来控制体积。
6. **npm 平台包分发**：主包加 `@scope/opentmd-<os>-<arch>` 的 optionalDependencies 模式，前端开发者无需 Go 环境即可安装。
7. **分发常量集中在一个文件**（端口、进程名、安装目录、资产前缀、各端点），fork 换品牌时只改一处。
8. **AGENTS.md 式的“验证与交付”清单**：明确规定改动前的检查、合并前必须跑的命令、禁止的操作（例如不要随意 `go get -u`），写进 `OPENTMD.md`。
9. **评测**：用 headless `-p --output-format jsonl` 跑固定用例，由另一个模型评审，并在两个 Provider 或两个版本之间做配对对比，用于回归检测和 Provider 选择。
10. **CHANGELOG 编译进二进制**：用 `go:embed CHANGELOG.md` 提供 `/changelog`。
