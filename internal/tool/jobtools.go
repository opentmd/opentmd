package tool

import (
	"context"
	"encoding/json"
	"time"

	"github.com/opentmd/opentmd-cli/internal/llm"
)

func (r *Runtime) registerJobTools() {
	r.Register(llm.ToolDefinition{
		Name:        "bash_start",
		Description: "Start a long-running shell command in the background (dev server, watcher, slow build). Returns a job_id; use bash_poll to read output and bash_kill to stop it.",
		Parameters:  objParam(map[string]any{"command": strParam("Shell command")}, "command"),
	}, r.bashStart)
	r.Register(llm.ToolDefinition{
		Name:        "bash_poll",
		Description: "Read new output and status of a background job. wait_until=exit waits for the job to finish, output waits for new output; wait_ms is capped at 60000.",
		Parameters: objParam(map[string]any{
			"job_id":     strParam("Job id from bash_start"),
			"wait_until": strParam("exit or output (default: return immediately)"),
			"wait_ms":    intParam("Max wait in milliseconds"),
		}, "job_id"),
	}, r.bashPoll)
	r.Register(llm.ToolDefinition{
		Name:        "bash_kill",
		Description: "Terminate a background job and its child processes.",
		Parameters:  objParam(map[string]any{"job_id": strParam("Job id")}, "job_id"),
	}, r.bashKill)
}

func (r *Runtime) bashStart(_ context.Context, args json.RawMessage) (string, error) {
	a, err := parseArgs[bashArgs](args, "bash_start")
	if err != nil {
		return "", err
	}
	if r.sandboxErr != nil {
		return "", r.sandboxErr
	}
	j, err := r.jobs.StartSandboxed(r.sandbox, a.Command, r.WorkDir())
	if err != nil {
		return "", err
	}
	return "job_id: " + j.ID + "\n" + j.Poll(300*time.Millisecond, false), nil
}

type pollArgs struct {
	JobID     string `json:"job_id"`
	WaitUntil string `json:"wait_until"`
	WaitMS    int    `json:"wait_ms"`
}

func (r *Runtime) bashPoll(ctx context.Context, args json.RawMessage) (string, error) {
	a, err := parseArgs[pollArgs](args, "bash_poll")
	if err != nil {
		return "", err
	}
	j, err := r.jobs.Get(a.JobID)
	if err != nil {
		return "", err
	}
	wait := time.Duration(a.WaitMS) * time.Millisecond
	if a.WaitUntil != "" && wait == 0 {
		wait = 10 * time.Second
	}
	return j.Poll(wait, a.WaitUntil == "exit"), nil
}

func (r *Runtime) bashKill(_ context.Context, args json.RawMessage) (string, error) {
	a, err := parseArgs[pollArgs](args, "bash_kill")
	if err != nil {
		return "", err
	}
	j, err := r.jobs.Get(a.JobID)
	if err != nil {
		return "", err
	}
	j.Kill()
	return "killed " + a.JobID, nil
}
