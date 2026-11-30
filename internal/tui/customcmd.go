package tui

import (
	"fmt"
	"strings"
	"time"

	"github.com/opentmd/opentmd-cli/internal/command"
)

const customCmdTTL = 2 * time.Second

// customCmdCache avoids re-reading the commands directories on every keystroke
// while the slash menu is open.
type customCmdCache struct {
	cmds []command.Command
	at   time.Time
}

func (m *Model) customCommands() []command.Command {
	if m.agent == nil {
		return nil
	}
	if time.Since(m.customCmds.at) > customCmdTTL {
		m.customCmds.cmds = command.Load(m.agent.WorkDir())
		m.customCmds.at = time.Now()
	}
	return m.customCmds.cmds
}

func (m *Model) commandsSummary() string {
	m.customCmds.at = time.Time{}
	cmds := m.customCommands()
	if len(cmds) == 0 {
		return "未找到自定义命令（放在 .opentmd/commands/<name>.md 或 ~/.opentmd/commands/，兼容 .claude/commands/）"
	}
	var sb strings.Builder
	sb.WriteString("自定义命令:\n")
	for _, c := range cmds {
		fmt.Fprintf(&sb, "  /%s", c.Name)
		if c.ArgumentHint != "" {
			fmt.Fprintf(&sb, " %s", c.ArgumentHint)
		}
		if c.Description != "" {
			fmt.Fprintf(&sb, "  %s", c.Description)
		}
		sb.WriteString("\n")
	}
	return strings.TrimRight(sb.String(), "\n")
}
