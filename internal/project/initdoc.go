package project

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

// ErrInstructionsExist is returned by Init when an instruction file is already present.
type ErrInstructionsExist struct{ Path string }

func (e *ErrInstructionsExist) Error() string {
	return fmt.Sprintf("项目指令文件已存在: %s（使用 --force 覆盖 OPENTMD.md）", e.Path)
}

// ScanResult is the repository summary used to render OPENTMD.md.
type ScanResult struct {
	Name     string
	Stacks   []string
	Commands []Command
	Dirs     []string
	Scripts  []string
}

// Command is a build/test/lint command discovered in the repository.
type Command struct {
	Cmd  string
	Note string
}

var makeTargetRe = regexp.MustCompile(`^([A-Za-z0-9_-]+):`)

var skipDirs = map[string]bool{
	"node_modules": true, "vendor": true, "dist": true, "bin": true, "build": true,
	"coverage": true, "target": true, "__pycache__": true,
}

// Scan inspects workDir for stack markers, commands and layout. Only commands
// whose source file exists are reported.
func Scan(workDir string) ScanResult {
	res := ScanResult{Name: filepath.Base(workDir)}
	has := func(name string) bool {
		_, err := os.Stat(filepath.Join(workDir, name))
		return err == nil
	}

	if has("go.mod") {
		res.Stacks = append(res.Stacks, "Go")
		res.Commands = append(res.Commands,
			Command{"go build ./...", "编译"},
			Command{"go test ./...", "测试"},
		)
	}
	if has("package.json") {
		res.Stacks = append(res.Stacks, "Node.js")
		res.Commands = append(res.Commands, npmCommands(filepath.Join(workDir, "package.json"))...)
	}
	if has("Cargo.toml") {
		res.Stacks = append(res.Stacks, "Rust")
		res.Commands = append(res.Commands, Command{"cargo build", "编译"}, Command{"cargo test", "测试"})
	}
	if has("pyproject.toml") || has("requirements.txt") {
		res.Stacks = append(res.Stacks, "Python")
		res.Commands = append(res.Commands, Command{"pytest", "测试（若项目使用 pytest）"})
	}
	if has("pom.xml") {
		res.Stacks = append(res.Stacks, "Java")
		res.Commands = append(res.Commands, Command{"mvn test", "测试"})
	}
	if has("Makefile") {
		res.Commands = append(res.Commands, makeCommands(filepath.Join(workDir, "Makefile"))...)
	}

	if entries, err := os.ReadDir(filepath.Join(workDir, "scripts")); err == nil {
		for _, e := range entries {
			if !e.IsDir() && strings.HasSuffix(e.Name(), ".sh") {
				res.Scripts = append(res.Scripts, "scripts/"+e.Name())
			}
		}
	}

	if entries, err := os.ReadDir(workDir); err == nil {
		for _, e := range entries {
			n := e.Name()
			if e.IsDir() && !strings.HasPrefix(n, ".") && !skipDirs[n] {
				res.Dirs = append(res.Dirs, n)
			}
		}
	}
	sort.Strings(res.Dirs)
	sort.Strings(res.Scripts)
	return res
}

func npmCommands(path string) []Command {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	var pkg struct {
		Scripts map[string]string `json:"scripts"`
	}
	if json.Unmarshal(data, &pkg) != nil {
		return nil
	}
	var out []Command
	for _, name := range []string{"build", "test", "lint", "dev", "start"} {
		if _, ok := pkg.Scripts[name]; ok {
			out = append(out, Command{"npm run " + name, "package.json scripts." + name})
		}
	}
	return out
}

func makeCommands(path string) []Command {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	want := map[string]bool{"build": true, "test": true, "lint": true, "check": true}
	var out []Command
	seen := map[string]bool{}
	for _, line := range strings.Split(string(data), "\n") {
		m := makeTargetRe.FindStringSubmatch(line)
		if m != nil && want[m[1]] && !seen[m[1]] {
			seen[m[1]] = true
			out = append(out, Command{"make " + m[1], "Makefile"})
		}
	}
	return out
}

// Render produces the OPENTMD.md draft for a scan result.
func Render(r ScanResult) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# %s\n\n", r.Name)
	b.WriteString("> 由 `opentmd init` 生成的草稿，请按项目实际情况补充。\n\n")

	b.WriteString("## 项目概述\n\n")
	if len(r.Stacks) > 0 {
		fmt.Fprintf(&b, "- 技术栈：%s\n", strings.Join(r.Stacks, "、"))
	} else {
		b.WriteString("- 技术栈：（待补充）\n")
	}
	b.WriteString("- 简介：（待补充）\n\n")

	b.WriteString("## 常用命令\n\n")
	if len(r.Commands) == 0 && len(r.Scripts) == 0 {
		b.WriteString("（未检测到构建/测试命令，请补充）\n\n")
	} else {
		b.WriteString("```bash\n")
		for _, c := range r.Commands {
			fmt.Fprintf(&b, "%s  # %s\n", c.Cmd, c.Note)
		}
		for _, s := range r.Scripts {
			fmt.Fprintf(&b, "./%s\n", s)
		}
		b.WriteString("```\n\n")
	}

	if len(r.Dirs) > 0 {
		b.WriteString("## 目录结构\n\n")
		for _, d := range r.Dirs {
			fmt.Fprintf(&b, "- `%s/`\n", d)
		}
		b.WriteString("\n")
	}

	b.WriteString("## 约定\n\n- （代码风格、测试位置、提交规范等，待补充）\n")
	return b.String()
}

// Init writes OPENTMD.md into workDir. It refuses to run when any known
// instruction file exists, unless force is set (which only replaces OPENTMD.md).
func Init(workDir string, force bool) (string, error) {
	target := filepath.Join(workDir, "OPENTMD.md")
	if existing, _ := findInstructionsCaseInsensitive(workDir); existing != "" {
		if !force || filepath.Base(existing) != "OPENTMD.md" {
			return "", &ErrInstructionsExist{Path: existing}
		}
		target = existing
	}
	if err := os.WriteFile(target, []byte(Render(Scan(workDir))), 0o644); err != nil {
		return "", err
	}
	return target, nil
}
