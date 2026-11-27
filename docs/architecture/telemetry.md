# 遥测（Telemetry）

匿名、可选、**默认关闭**。位于 `internal/telemetry/`。

## 开关优先级

1. `DO_NOT_TRACK=1` → 强制关闭
2. `OPENTMD_TELEMETRY=0/false/off/no` → 关闭
3. `OPENTMD_TELEMETRY=1/true/on/yes` → 开启
4. `~/.opentmd/telemetry/enabled` 标记文件存在 → 开启
5. 否则关闭（`reason: default off`）

`OPENTMD_TELEMETRY_ENDPOINT` 为空时不会上传，事件只留在本机队列。**不会**向任何默认服务器上报。

## 事件与脱敏

`Recorder.Record(name, fields)` 在序列化前执行 `Scrub`：

- 丢弃键名包含 `token / secret / password / api_key / authorization / cookie / credential / private_key` 的字段
- 丢弃 `prompt / content / message / args / output / diff / command / path`
- 递归处理 map/slice；字符串截断到 200 字符

当前运行时只记录内容无关的 `turn_complete`：

```json
{"event":"turn_complete","at":"...","mode":"edits","stop_reason":"complete",
 "model":"deepseek-chat","provider":"deepseek"}
```

## 队列

```
~/.opentmd/telemetry/queue/<date>-<pid>.ndjson
```

每个事件一行，目录 `0700`、文件 `0600`。`clear` 删除队列，`dump` 打印原始行。

## 上传语义（`Upload`）

| 响应 | 行为 |
|---|---|
| 2xx | 删除该批次 |
| 400 / 413 / 422 | 丢弃该批次（永久拒绝） |
| 401 / 403 | 保留，返回 1h 退避 |
| 429 | 保留，使用 `Retry-After`（缺省 5m） |
| 5xx / 网络错误 | 保留，下次重试 |

## CLI

```bash
opentmd telemetry status     # 开关、原因、队列、待发送数、endpoint
opentmd telemetry enable     # 写 opt-in 标记
opentmd telemetry disable    # 删除标记
opentmd telemetry dump       # 打印队列 NDJSON
opentmd telemetry clear      # 清空队列
opentmd telemetry upload --endpoint https://example.com/ingest
```

## 配置

环境变量见 [配置指南 — 环境变量](../user-guide/configuration.md#环境变量)。
