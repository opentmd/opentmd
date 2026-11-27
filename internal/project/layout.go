package project

import (
	"fmt"
	"os"
	"path/filepath"
)

const DirName = ".opentmd"

// LayoutSubdirs are created under <project>/.opentmd on startup.
var LayoutSubdirs = []string{"skills", "agents", "rules", "local"}

func Dir(workDir string) string {
	return filepath.Join(workDir, DirName)
}

func SkillsDir(workDir string) string {
	return filepath.Join(Dir(workDir), "skills")
}

func AgentsDir(workDir string) string {
	return filepath.Join(Dir(workDir), "agents")
}

func RulesDir(workDir string) string {
	return filepath.Join(Dir(workDir), "rules")
}

func LocalDir(workDir string) string {
	return filepath.Join(Dir(workDir), "local")
}

func GraphCachePath(workDir string) string {
	return filepath.Join(Dir(workDir), "graph.gob")
}

// Ensure creates the project .opentmd layout and optional starter files.
func Ensure(workDir string) error {
	root := Dir(workDir)
	if err := os.MkdirAll(root, 0o755); err != nil {
		return fmt.Errorf("create project opentmd dir: %w", err)
	}
	for _, name := range LayoutSubdirs {
		sub := filepath.Join(root, name)
		if err := os.MkdirAll(sub, 0o755); err != nil {
			return fmt.Errorf("create %q: %w", sub, err)
		}
	}
	if err := ensureExampleSkill(root); err != nil {
		return err
	}
	if err := writeIfMissing(filepath.Join(root, "agents", "reviewer.md"), exampleAgent); err != nil {
		return err
	}
	if err := writeIfMissing(filepath.Join(root, "rules", "example.md"), exampleRule); err != nil {
		return err
	}
	if err := ensureProjectMCPConfig(root); err != nil {
		return err
	}
	if err := ensureProjectHooksConfig(root); err != nil {
		return err
	}
	if err := ensureLocalGitkeep(root); err != nil {
		return err
	}
	return nil
}

func ensureProjectMCPConfig(root string) error {
	path := filepath.Join(root, "mcp.json")
	if _, err := os.Stat(path); err == nil {
		return nil
	}
	example := `{
  "mcpServers": {
    "example": {
      "command": "echo",
      "args": ["MCP server placeholder — replace with real command"],
      "disabled": true
    }
  }
}
`
	return os.WriteFile(path, []byte(example), 0o600)
}

func ensureProjectHooksConfig(root string) error {
	path := filepath.Join(root, "hooks.json")
	if _, err := os.Stat(path); err == nil {
		return nil
	}
	example := `{
  "hooks": {
    "pre_bash": {
      "event": "PreToolUse",
      "matcher": "bash",
      "command": "echo '{\"action\":\"allow\"}'",
      "disabled": true,
      "timeout_ms": 5000
    }
  }
}
`
	return os.WriteFile(path, []byte(example), 0o644)
}

func ensureLocalGitkeep(root string) error {
	path := filepath.Join(root, "local", ".gitkeep")
	if _, err := os.Stat(path); err == nil {
		return nil
	}
	return os.WriteFile(path, nil, 0o644)
}

func ensureExampleSkill(root string) error {
	dir := filepath.Join(root, "skills", "example")
	path := filepath.Join(dir, "SKILL.md")
	if _, err := os.Stat(path); err == nil {
		return nil
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	example := `---
name: example
description: "示例 Skill — 展示 SKILL.md 格式"
---

# Example Skill

用户参数: $ARGUMENTS

请按上述参数完成任务。
`
	return os.WriteFile(path, []byte(example), 0o644)
}

func writeIfMissing(path, content string) error {
	if _, err := os.Stat(path); err == nil {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, []byte(content), 0o644)
}

const exampleAgent = `---
name: reviewer
description: "只读代码审查 Agent — 审查改动中的 bug、逻辑错误和安全问题"
tools: read_file, grep, glob, list_directory, git_status, diagnostics, find_references, blast_radius
---

你是一名严格的代码审查员。只关注真正有影响的问题：bug、逻辑错误、并发/资源泄漏、安全漏洞、
错误处理缺失、与项目约定不一致之处；忽略纯风格问题。

工作方式：
1. 先用 git_status 了解改动范围，再阅读相关文件与调用方。
2. 对每个问题给出 文件:行号、问题描述、触发条件与修复建议。
3. 没有发现问题时明确说明“未发现高置信度问题”。
`

const exampleRule = `---
description: "示例 Rule — 删除 disabled 行即可生效"
# paths: ["**/*.go"]   # 可选：仅在处理匹配文件时适用
disabled: true
---

在这里写下需要模型每轮都遵守的规则，例如：
- 修改代码后必须运行相关测试。
- 新增用户可见功能时同步更新文档。
`
