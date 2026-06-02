package main

import (
	"bytes"
	"context"
	"fmt"
	"os/exec"
	"runtime"
	"strings"
	"sync"
	"time"
)

// ── background job registry ────────────────────────────────────────────────

type bgJob struct {
	id      string
	command string
	cmd     *exec.Cmd
	buf     *limitedBuf
	cancel  context.CancelFunc
	mu      sync.Mutex
	done    bool
	exitErr error
	started time.Time
}

type limitedBuf struct {
	mu   sync.Mutex
	data []byte
	max  int
}

func (b *limitedBuf) Write(p []byte) (n int, err error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.data = append(b.data, p...)
	if len(b.data) > b.max {
		// Drop from the front, keep the tail.
		b.data = b.data[len(b.data)-b.max/2:]
	}
	return len(p), nil
}

func (b *limitedBuf) Tail(n int) string {
	b.mu.Lock()
	defer b.mu.Unlock()
	lines := bytes.Split(b.data, []byte("\n"))
	if n > 0 && len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return strings.TrimSpace(string(bytes.Join(lines, []byte("\n"))))
}

var (
	bgJobMu  sync.Mutex
	bgJobs   = map[string]*bgJob{}
	bgNextID int
)

func toolBackgroundRun(command, timeoutMinutesStr string) string {
	if command == "" {
		return "error: command is required"
	}
	if blocked, reason := commandSafetyCheck(command); blocked {
		return "security block: " + reason
	}
	timeoutMins := 30
	if timeoutMinutesStr != "" {
		fmt.Sscanf(timeoutMinutesStr, "%d", &timeoutMins)
	}

	bgJobMu.Lock()
	bgNextID++
	id := fmt.Sprintf("bg-%d", bgNextID)
	bgJobMu.Unlock()

	ctx, cancel := context.WithTimeout(context.Background(), time.Duration(timeoutMins)*time.Minute)

	var cmd *exec.Cmd
	if runtime.GOOS == "windows" {
		cmd = exec.CommandContext(ctx, "powershell", "-NoProfile", "-NonInteractive", "-Command", command)
	} else {
		cmd = exec.CommandContext(ctx, "sh", "-c", command)
	}

	buf := &limitedBuf{max: 256 * 1024}
	cmd.Stdout = buf
	cmd.Stderr = buf

	job := &bgJob{
		id:      id,
		command: command,
		cmd:     cmd,
		buf:     buf,
		cancel:  cancel,
		started: time.Now(),
	}

	if err := cmd.Start(); err != nil {
		cancel()
		return fmt.Sprintf("error starting command: %v", err)
	}

	bgJobMu.Lock()
	bgJobs[id] = job
	bgJobMu.Unlock()

	// Wait in background and record exit status.
	go func() {
		err := cmd.Wait()
		cancel()
		job.mu.Lock()
		job.done = true
		job.exitErr = err
		job.mu.Unlock()
	}()

	return fmt.Sprintf("started job %s (PID %d, timeout %dm)\nUse process_list(%s) to check output.", id, cmd.Process.Pid, timeoutMins, id)
}

func toolKillProcess(idOrName string) string {
	if idOrName == "" {
		return "error: id_or_name is required"
	}
	bgJobMu.Lock()
	defer bgJobMu.Unlock()

	// Try direct job ID first.
	if job, ok := bgJobs[idOrName]; ok {
		job.cancel()
		if job.cmd.Process != nil {
			_ = job.cmd.Process.Kill()
		}
		job.mu.Lock()
		job.done = true
		job.mu.Unlock()
		return fmt.Sprintf("killed job %s", idOrName)
	}

	// Try matching by command substring.
	killed := 0
	for _, job := range bgJobs {
		if strings.Contains(job.command, idOrName) {
			job.cancel()
			if job.cmd.Process != nil {
				_ = job.cmd.Process.Kill()
			}
			job.mu.Lock()
			job.done = true
			job.mu.Unlock()
			killed++
		}
	}
	if killed > 0 {
		return fmt.Sprintf("killed %d job(s) matching %q", killed, idOrName)
	}
	return fmt.Sprintf("no job found matching %q", idOrName)
}

func toolProcessList(filter string) string {
	bgJobMu.Lock()
	defer bgJobMu.Unlock()

	if len(bgJobs) == 0 {
		return "no background jobs"
	}

	var sb strings.Builder
	for _, job := range bgJobs {
		job.mu.Lock()
		done := job.done
		exitErr := job.exitErr
		job.mu.Unlock()

		// If a specific job is requested, show more output.
		if filter != "" && filter != job.id && !strings.Contains(job.command, filter) {
			continue
		}

		status := "running"
		if done {
			if exitErr == nil {
				status = "done (exit 0)"
			} else {
				status = fmt.Sprintf("done (%v)", exitErr)
			}
		}
		age := time.Since(job.started).Round(time.Second)
		sb.WriteString(fmt.Sprintf("[%s] %s  (%s, started %s ago)\n", job.id, status, job.command, age))

		// Show tail of output.
		tailLines := 5
		if filter == job.id {
			tailLines = 50
		}
		tail := job.buf.Tail(tailLines)
		if tail != "" {
			for _, line := range strings.Split(tail, "\n") {
				sb.WriteString("  " + line + "\n")
			}
		}
	}
	result := strings.TrimSpace(sb.String())
	if result == "" {
		return fmt.Sprintf("no jobs matching %q", filter)
	}
	return result
}

func toolGetJobOutput(jobID string) string {
	if jobID == "" {
		return "error: job_id is required"
	}
	bgJobMu.Lock()
	job, ok := bgJobs[jobID]
	bgJobMu.Unlock()
	if !ok {
		return fmt.Sprintf("error: job %q not found", jobID)
	}
	job.mu.Lock()
	done := job.done
	exitErr := job.exitErr
	job.mu.Unlock()

	status := "running"
	if done {
		if exitErr == nil {
			status = "done (exit 0)"
		} else {
			status = fmt.Sprintf("done (%v)", exitErr)
		}
	}
	output := job.buf.Tail(200)
	if output == "" {
		output = "(no output yet)"
	}
	return fmt.Sprintf("[%s] %s\n%s", jobID, status, output)
}
