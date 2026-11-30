package shell

import (
	"context"
	"fmt"
	"os/exec"
	"strings"
	"sync"
	"time"
)

const (
	maxJobs      = 64
	jobBufferCap = 256 * 1024
	maxPollWait  = 60 * time.Second
)

// Job is a background shell command with a bounded output buffer.
type Job struct {
	ID string

	mu     sync.Mutex
	cmd    *exec.Cmd
	buf    []byte
	read   int // bytes of buf already returned by Poll
	done   chan struct{}
	exit   int
	killed bool
}

type JobManager struct {
	mu   sync.Mutex
	next int
	jobs map[string]*Job
}

func NewJobManager() *JobManager { return &JobManager{jobs: map[string]*Job{}} }

func (j *Job) Write(p []byte) (int, error) {
	j.mu.Lock()
	defer j.mu.Unlock()
	j.buf = append(j.buf, p...)
	if over := len(j.buf) - jobBufferCap; over > 0 {
		j.buf = j.buf[over:] // drop oldest
		j.read -= over
		if j.read < 0 {
			j.read = 0
		}
	}
	return len(p), nil
}

// Start launches command unrestricted.
func (m *JobManager) Start(command, workDir string) (*Job, error) {
	return m.StartSandboxed(nil, command, workDir)
}

// StartSandboxed launches command, wrapped in sb when non-nil.
func (m *JobManager) StartSandboxed(sb *Sandbox, command, workDir string) (*Job, error) {
	command = strings.TrimSpace(command)
	if command == "" {
		return nil, fmt.Errorf("command is empty")
	}
	m.mu.Lock()
	running := 0
	for _, j := range m.jobs {
		select {
		case <-j.done:
		default:
			running++
		}
	}
	if running >= maxJobs {
		m.mu.Unlock()
		return nil, fmt.Errorf("too many background jobs (%d)", maxJobs)
	}
	m.next++
	j := &Job{ID: fmt.Sprintf("bg-%d", m.next), done: make(chan struct{})}
	m.jobs[j.ID] = j
	m.mu.Unlock()

	cmd := sb.commandContext(context.Background(), command)
	cmd.Dir = workDir
	cmd.Stdout, cmd.Stderr = j, j
	setProcessGroup(cmd)
	j.cmd = cmd
	if err := cmd.Start(); err != nil {
		m.mu.Lock()
		delete(m.jobs, j.ID)
		m.mu.Unlock()
		return nil, fmt.Errorf("start: %w", err)
	}
	go func() {
		err := cmd.Wait()
		j.mu.Lock()
		if ee, ok := err.(*exec.ExitError); ok {
			j.exit = ee.ExitCode()
		} else if err != nil {
			j.exit = -1
		}
		j.mu.Unlock()
		close(j.done)
	}()
	return j, nil
}

func (m *JobManager) Get(id string) (*Job, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	j, ok := m.jobs[id]
	if !ok {
		return nil, fmt.Errorf("unknown job %q", id)
	}
	return j, nil
}

// Poll returns output produced since the last poll and the job status. With
// untilExit it waits (up to wait) for exit; otherwise for any new output.
func (j *Job) Poll(wait time.Duration, untilExit bool) string {
	if wait > maxPollWait {
		wait = maxPollWait
	}
	deadline := time.After(wait)
	tick := time.NewTicker(50 * time.Millisecond)
	defer tick.Stop()
loop:
	for wait > 0 {
		select {
		case <-j.done:
			break loop
		case <-deadline:
			break loop
		case <-tick.C:
			if !untilExit && j.pending() > 0 {
				break loop
			}
		}
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	out := string(j.buf[j.read:])
	j.read = len(j.buf)
	status := "running"
	select {
	case <-j.done:
		status = fmt.Sprintf("exited (code %d)", j.exit)
		if j.killed {
			status = "killed"
		}
	default:
	}
	return "status: " + status + "\n" + out
}

func (j *Job) pending() int {
	j.mu.Lock()
	defer j.mu.Unlock()
	return len(j.buf) - j.read
}

func (j *Job) Kill() {
	j.mu.Lock()
	j.killed = true
	j.mu.Unlock()
	killProcessGroup(j.cmd)
}

// KillAll terminates every running job (called on shutdown).
func (m *JobManager) KillAll() {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, j := range m.jobs {
		select {
		case <-j.done:
		default:
			j.Kill()
		}
	}
}
