# 开发、验证与门禁

> 这一层的规则不是风格偏好，是踩过坑之后留下来的执行约束。历史数字与事故过程记在 `docs/development-verification-notes.md`，这里只保留**当前有效**的做法。

## 1. 构建与 profile

workspace 版本 `5.2.8`，edition 2021，`members = ["crates/*"]`，`default-members = ["crates/atomcode-cli","crates/atomcode-daemon","crates/atomcode-telemetry"]`，`exclude = ["vendor/crossterm"]`。

| profile | 设置 | 理由 |
|---|---|---|
| `release` | `opt-level="z"`、`lto=true`、`codegen-units=1`、`strip=true`、`panic="abort"` | 体积优先 |
| `test` | `debug = "line-tables-only"` | 自己的 40 万行不再生成完整 DWARF；panic 与 backtrace 仍有函数名与行号 |
| `dev` | `debug = "line-tables-only"` | 同上 |
| `dev.package."*"` | `debug = 0` | 487 个依赖不留 DWARF，panic 仍有符号名 |
| `clipboard-diagnostic` | 继承 release + `debug=2`、`strip="none"` | Windows 剪贴板崩溃诊断专用 |

三条明确不要做的：

- 不加 `[profile.dev.build-override] opt-level = 3`；
- 不重复尝试已排除的方案（macOS 链接器替换、sccache、只剥测试 binary 调试信息）；
- 不把未量过的 target 体积/链接收益说成已证实，也不声称能减少最终二进制大小。

代价说清楚：`line-tables-only` 失去的是调试器里看局部变量和单步的类型信息。真要单步某个 crate，临时加 `[profile.dev.package.atomcode-xxx] debug = 2` 再编那一个包；注意改 profile 会让**所有** worktree 的 target 整体失效。

`[patch.crates-io] crossterm = { path = "vendor/crossterm" }` 是 vendored 依赖，不要顺手删。

## 2. 门禁脚本（`gates/`）

| 脚本 | 断言什么 |
|---|---|
| `compile.sh` | `cargo check --workspace --all-targets`——**每个 crate 的测试都能编译** |
| `layers.sh` | 五层依赖方向（各 `Cargo.toml` 的**直接** atomcode 依赖） |
| `harness-layer.baseline` | harness 混层债基线，只能变小 |
| `product-dir.sh` / `product-dir.spec.sh` | 库代码里不出现产品目录字面量，基线 0 |
| `tui.sh` / `tui-layers.sh` / `tui-i18n.sh` / `tui-string-slice.sh` / `tui-test-count.sh` | TUI 的分层、本地化、切片安全、测试数量基线 |
| `tui-negative.sh` | TUI 负样本（断言某些东西**没有**回来） |
| `differential.baseline` | 差分台棘轮基线 |

### 2.1 为什么编译门必须是 `check` 而不是 `run`

`gates/compile.sh` 的注释记录了两起真实事故：

- `atomcode-host-api` 契约加变体后，两处逐变体列举的 match 没补——从那次提交起 `cargo nextest run -p atomcode-host-api` **编译不过**；
- `capabilities` 的 `session/snapshot.rs` 被测代码把字符串换成枚举，测试还在 `.contains(...)`——而 `session` 挂在**非默认 feature** 下，`cargo nextest run -p atomcode-capabilities`（默认 feature 是 provider + tools）**根本不会编译那个文件**。

更早还有 `ToolMiddleware::after` 签名漂移在 `kernel/tests/conformance.rs` 里躺了一周并随 v5.0.9 发了出去。

结论：**"按 crate 跑测试"这把尺子在结构上就看不见这类腐烂**。CI 里本来就有这条阻塞检查，但 CI 只在 push 时跑，本地连着合几天才推一次就漏了。所以这个脚本把那同一道闸搬到本地、在合之前跑。

代价：热态实测 20.7 秒（2026-09-23）。`check` 不做代码生成也不链接，远比 `nextest run --workspace` 便宜——后者会构建 91 个测试二进制、一次吃掉 8.5GB 磁盘（曾把磁盘顶到 99%）。**这里绝不要改成 `run`。**

## 3. 测试

| 做法 | 命令 |
|---|---|
| 跑某个 crate 的测试 | `cargo nextest run -p <crate>`（不用 `cargo test`） |
| 不要随手 `--workspace` | 不同 feature 变体与测试链接会耗尽磁盘 |
| doctest | nextest **不跑** doctest；需要时 `cargo test --doc -p <crate>` |
| 跨 crate / 协议 / 持久化 / 构建配置变更 | 才跑相关 workspace 检查 |
| 已完成相同编译验证 | 不紧接着重复 `cargo check` |

异步时间测试：新增 async 测试若被测路径有超时、重试或退避，用

```rust
#[tokio::test(flavor = "current_thread", start_paused = true)]
```

断言仍打在实际可观测结果上。转换既有测试前先查 `elapsed` 与真实并行依赖（`std::thread` / `spawn_blocking` / `block_on`）；上界时间断言用 `tokio::time::Instant`（虚拟钟下 `std::time::Instant` 会恒真），要求真实等待的下界测试**不得**转换。

各 crate 的测试约定：

| crate | 约定 |
|---|---|
| `atomcode-tui` | 单元测试按**中文**断言（`lib.rs:124-128` 的 `#[ctor]` 设 locale）；英文由 `tests/language.rs`（独立二进制，独占 locale）覆盖 |
| `atomcode-cli` | 同样按中文断言；要两种语言都断言的测试自己设 locale（如 `resume_hint_line`） |
| 各 crate | `#[ctor]` 把 `ATOMCODE_HOME` 指向临时目录（`test_support::isolate_home`），单元测试不污染真实 `~/.atomcode` |
| 关键判据 | `harness/tests/team.rs`、`coding/tests/runtime_criteria.rs`、`coding/tests/mount_wiring.rs` 等，每个承诺都先被证伪过一次才留下 |

## 4. 格式化

- 交付前 `cargo fmt --all`，并要求 `cargo fmt --all -- --check` 退出 0；
- **纯格式改动单独成 commit**，不混进功能提交；
- 若未修改文件在 fmt 后仍不收敛，检查 match arm 长字符串：改用块和 `\` 续行，**不得给门加回 `continue-on-error`**。

## 5. `Cargo.lock`

- 提交/push 前检查：`hkdf`、`hmac`、`zeroize_derive` 三个 package 名必须均为 **0**（私有 crypto overlay 在场的痕迹）。`subtle` / `zeroize` 是合法依赖，不在判据内。
- 不确定 index 标志时用 `git ls-files -v Cargo.lock` 核对；`skip-worktree` 只对本 clone 生效，且会阻止目标 lock 不同的 checkout/switch/pull——切换前清除，需要时再设回。`assume-unchanged` 不是可靠替代。
- 发现污染：用干净 commit 的 lock 加回其后的合法依赖变化并逐项审查 diff；**不得**用 `cargo update` / `cargo generate-lockfile` 修复。
- `workspace.exclude` 挡不住 optional path 依赖进入 lock，别重复试。
- 不把 `Cargo.lock` 加进 `.gitignore`，也不从仓库删除——可复现发布依赖它。

## 6. 分层与目录约束（写代码时会撞到的）

| 约束 | 落点 |
|---|---|
| kernel / plexus 零 atomcode 内部依赖 | `gates/layers.sh` |
| harness 混层债只能变小 | `gates/harness-layer.baseline` |
| 库不写产品目录字面量、不读 `ATOMCODE_HOME` | `gates/product-dir.sh`（基线 0） |
| 凭据不进配置树、不进 `describe_self` | `coding/tests/mount_wiring.rs::a_configured_credential_never_enters_the_config_tree` |
| 产品目录可改名的判据 | `coding/tests/runtime_criteria.rs::a_runtime_under_another_name_keeps_to_its_own_dirs` |
| TUI 分层 / 本地化 / 切片安全 | `gates/tui-*.sh` |
| 差分台（旧引擎的事件流） | `coding/tests/differential.rs` + `tests/golden/differential/`，golden **不可重录** |

## 7. 改代码前的检查（按风险分级）

普通局部修改按风险做最小检查。涉及 **runtime 生命周期、公共协议、持久化、安全边界、跨 crate 依赖、兼容面退役**时，开始修改前必须：

1. 记录当前 branch、commit SHA、worktree 状态；
2. 搜索目标符号的生产方、消费者、持久化点、转换边界；
3. 看相关文件近期 Git 历史，确认任务没有已经实现或改变方向；
4. 写明状态 owner、目标边界、失败语义；
5. 若是退役任务，写明预计删除的旧 surface，而不只是新增内容。

发现 dirty worktree 时保留用户改动；不擅自重置、覆盖、删除，也不借架构任务重构无关代码。

## 8. 兼容面退役的四态

只适用于**正在删除**的旧协议/旧格式/旧 API/fallback，普通功能开发不套用：

1. 逻辑已实现（新 owner 有能力）；
2. 消费者已切换（目标 driver/服务用新路径）；
3. legacy fallback 仍保留（旧入口/格式写入/handler/回退仍可达）；
4. legacy 接口面已退役（旧调用点、类型、handler、依赖、fallback 全删，并通过验证）。

**只有第 4 种能叫"已退役"**。兼容格式仍可读但已是独立单向 importer 时，必须报告 importer 仍保留，不得说格式已经删除。

退役报告必须覆盖：生产发送点/处理方/事件消费者/持久化读写方；CLI、TUI、daemon、headless、background、ACP 的实际入口；旧类型/handler/feature flag/fallback/依赖是否仍可达；删除或迁移的测试；新旧格式的失败、取消、恢复、降级语义。

本产品已完成的退役：core legacy `AgentClient`/`AgentCommand`/`AgentEvent`、v1 engine、`atomcode-bridge`、`atomcode-core` crate、手写装配链（`parts::assemble` / `build_coding_agent`）与 `ATOMCODE_ENGINE` 开关、`tuix`、`TranscriptHook`、harness 自己的 JSONL 行。

**不得**重新引入：bridge、双 endpoint、v1/v2 选择开关、core driver fallback、第二套装配或引擎选择开关、core session 磁盘模型、core facade。

## 9. 提交与交付

- commit 的自然语言部分跟随当前对话语言；Conventional Commit 的 type/scope 与代码标识符不变；
- 交付说明按实际影响覆盖 CLI / TUI / daemon / headless / background / session resume / approval / cancel / provider reload / 持久化兼容；**不受影响的入口不机械重复验证**；
- 普通功能或修复报告：行为变化、风险、验证结果、已知未验证范围——不强套迁移模板；
- 退役任务报告：验证基线、达到的四态、实际删除项、仍保留的 importer/legacy surface、测试结果、唯一下一步；没删的旧类型/handler/依赖/fallback 必须说明"尚未退役"。

## 10. ADR 索引（与本文相关的）

| ADR | 内容 |
|---|---|
| 0001 | runtime 拥有的会话切换 |
| 0002 | runtime 拥有的动态 MCP 工具目录 |
| 0003 | runtime 拥有的回合执行策略 |
| 0004 | 流是不可逆的块序列 |
| 0005 | 回合与步是坐标 |
| 0006 | TUI 是全屏，不是行内 |
| 0007 | 布局是带一套 op 的日志状态（已作废：可调布局被移除） |
| 0009 | 自我认知是一扇门，不是一句话 |
| 0010 | 每个面板都是一行 |
| 0011 / 0012 | 无头前端；tui 取代 tuix |
| 0014 | agent 拥有自己的会话与世界 |
| 0015 | 旁路模型缝与会话标题 |
| 0016 | 团队收件箱、唤醒与同伴消息 |
| 0021 | 前端契约按层拆分 |
| 0022 | tui 与 agent 是两个 App |
| 0023 | 会话是一个 realm |
| **0024** | **会话日志是权威** |
| 0025 | 块可以按终端能力改变形状 |
| 0027 | 位图是一个 cell 网格 |
| 0030 | 质量与权限无关 |

ADR 全文在 `docs/adr/`。

## 11. 已知未验证/待确认项

整理文档时发现、但没有在本轮改动的两点，留作后续核对：

1. `atomcode-capabilities` 的 `provider` feature 引用 `dep:socket2`，而 `socket2` 只在 Windows 目标的 optional 依赖里声明（`Cargo.toml:157` 对比 `:300`）——非 Windows 目标下该 `dep:` 引用是否成立需要单独确认。
2. `atomcode-tui` 的 `rows::SCREEN` 中 `[[insert]] name = "tui-commands-setup"` 出现了两次（`rows.rs:172-181`）。配置树对同 id insert 是"整体替换"，所以行为上无害，但看起来是复制粘贴遗留。
3. `crates/atomcode-coding/src/on_harness.rs:11` 的注释仍写"8 `AgentCommand`s in, 25 `AgentEvent`s out"，而当前两个枚举实际是 **14 个命令 / 33 个事件**（`kernel/src/event.rs`）。代码注释过期，不影响行为，但读代码时不要把那两个数字当成契约规模。
