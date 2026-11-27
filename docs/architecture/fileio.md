# 文件 I/O 模块

## 概述

文件 I/O 模块位于 `internal/fileio/`，提供安全的文件读取能力，支持大文件截断。

## 核心函数

### `Read(path string, maxBytes int) (string, error)`

- 空路径、目录、stat 失败都返回明确错误
- `maxBytes <= 0` 时使用 `DefaultMaxBytes = 64 KiB`
- 文件超过上限时只读前 `maxBytes` 字节，并追加
  `\n\n[truncated: showing first N bytes]`

### `Write(path, content string) error`

- 自动 `MkdirAll` 父目录，文件权限 `0644`
- 覆盖写；`Runtime` 在调用前触发 `filehistory` 备份

### `Edit(path, oldStr, newStr string) (string, error)`

- 读取全文，`oldStr` 必须存在，否则返回 `old_string not found`
- 只替换**第一处**，返回 `-old / +new` 预览（各截断 8 行）
- 需要替换多处时用 `search_replace` / `parallel_edit_files`

### 辅助

| 函数 | 行为 |
|---|---|
| `Exists(path) bool` | `os.Stat` 成功即存在 |
| `IsReadable(path) error` | 必须存在、非目录且可 `Open` |

## 安全边界

文件 I/O 本身不做路径沙箱：路径解析、工作区外审批与敏感路径拦截在
`internal/pathutil` + `internal/permission` 中完成；工具层只负责读写字节。

## 使用示例

```go
content, err := fileio.Read("./main.go", 32*1024)
if err != nil {
    // 处理错误
}
// content 可能带 truncation 标记
```

## 集成

`read_file` / `write_file` / `edit_file` 由 `internal/tool` 调用；大输出外存与分页由
`internal/tool/artifact.go` 处理，不在 `fileio` 中做头尾截断。
