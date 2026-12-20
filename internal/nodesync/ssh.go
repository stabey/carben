package nodesync

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"strings"

	"github.com/stabey/carben/internal/uitext"
)

// SSH runs scripts on a machine over ssh. Dest is a Host of ~/.ssh/config
// or user@host, checked by config.Node.Validate.
type SSH struct {
	Dest string
}

func (s SSH) Run(ctx context.Context, script string, stdout io.Writer, done <-chan struct{}) error {
	cmd := exec.CommandContext(ctx, "ssh",
		"-o", "BatchMode=yes", // keys and the agent only: never ask for a password
		"-o", "ConnectTimeout=15",
		"-o", "ServerAliveInterval=15",
		"-T", "--", s.Dest, "sh", "-s")
	cmd.Stdout = stdout
	var stderr tailBuffer
	cmd.Stderr = &stderr
	hideWindow(cmd)
	err := runSh(cmd, script, done)
	if err == nil {
		return nil
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	msg := strings.TrimSpace(stderr.String())
	var exit *exec.ExitError
	if errors.As(err, &exit) && exit.ExitCode() == 255 {
		if msg == "" {
			msg = err.Error()
		}
		return fmt.Errorf(uitext.Pick("连不上 %s：%s", "Cannot connect to %s: %s"), s.Dest, lastLine(msg))
	}
	if errors.Is(err, exec.ErrNotFound) {
		return errors.New(uitext.Pick("找不到 ssh 命令：Windows 上请在“可选功能”里装 OpenSSH 客户端", "SSH not found. On Windows, install OpenSSH Client under Optional features."))
	}
	if msg != "" {
		return fmt.Errorf("%s：%s", s.Dest, lastLine(msg))
	}
	return fmt.Errorf("%s: %w", s.Dest, err)
}

// runSh runs cmd, a sh that reads its script on standard input, and writes
// the script there. It closes that input once done is closed or cmd has
// exited, not before: until then sh waits for more of the script.
func runSh(cmd *exec.Cmd, script string, done <-chan struct{}) error {
	in, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	exited := make(chan struct{})
	go func() {
		io.WriteString(in, script)
		select {
		case <-done:
		case <-exited:
		}
		in.Close()
	}()
	err = cmd.Wait()
	close(exited)
	return err
}

func lastLine(s string) string {
	if i := strings.LastIndexByte(s, '\n'); i >= 0 {
		return strings.TrimSpace(s[i+1:])
	}
	return s
}

// tailBuffer keeps the last 8 KB written to it.
type tailBuffer struct{ b bytes.Buffer }

func (t *tailBuffer) Write(p []byte) (int, error) {
	t.b.Write(p)
	if over := t.b.Len() - 8<<10; over > 0 {
		t.b.Next(over)
	}
	return len(p), nil
}

func (t *tailBuffer) String() string { return t.b.String() }
func (t *tailBuffer) Bytes() []byte  { return t.b.Bytes() }
