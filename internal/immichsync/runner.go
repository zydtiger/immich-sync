package immichsync

import (
	"bytes"
	"context"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"strings"
)

// CmdResult captures stdout, stderr, and exit code from a subprocess.
type CmdResult struct {
	Stdout   string
	Stderr   string
	ExitCode int
}

// CommandRunner executes external CLI commands (uvx/osxphotos, immich).
type CommandRunner interface {
	Run(ctx context.Context, name string, args []string, extraEnv []string) (CmdResult, error)
}

// ExecRunner runs commands via os/exec.
type ExecRunner struct{}

// Run executes a subprocess non-interactively and captures stdout/stderr.
func (ExecRunner) Run(ctx context.Context, name string, args []string, extraEnv []string) (CmdResult, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	if len(extraEnv) > 0 {
		cmd.Env = append(os.Environ(), extraEnv...)
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	res := CmdResult{
		Stdout: stdout.String(),
		Stderr: stderr.String(),
	}
	if err != nil {
		if exitErr, ok := err.(*exec.ExitError); ok {
			res.ExitCode = exitErr.ExitCode()
			return res, fmt.Errorf("%s %s exited %d: %s", name, strings.Join(args, " "), res.ExitCode, firstLine(res.Stderr, res.Stdout))
		}
		res.ExitCode = -1
		return res, fmt.Errorf("run %s: %w", name, err)
	}
	return res, nil
}

func firstLine(stderr, stdout string) string {
	s := strings.TrimSpace(stderr)
	if s == "" {
		s = strings.TrimSpace(stdout)
	}
	if idx := strings.IndexByte(s, '\n'); idx >= 0 {
		s = s[:idx]
	}
	if len(s) > 240 {
		return s[:240] + "..."
	}
	return s
}

// noProxyEnv appends host (from authURL) to NO_PROXY / no_proxy so immich CLI
// reaches LAN hosts directly even when a local proxy is active.
func noProxyEnv(authURL string) []string {
	u, err := url.Parse(authURL)
	if err != nil || u.Hostname() == "" {
		return nil
	}
	host := u.Hostname()
	existing := os.Getenv("NO_PROXY")
	if existing == "" {
		existing = os.Getenv("no_proxy")
	}
	parts := strings.Split(existing, ",")
	for _, p := range parts {
		if strings.EqualFold(strings.TrimSpace(p), host) {
			return nil
		}
	}
	merged := host
	if strings.TrimSpace(existing) != "" {
		merged = existing + "," + host
	}
	return []string{"NO_PROXY=" + merged, "no_proxy=" + merged}
}
