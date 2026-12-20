package nodesync

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"regexp"
	"runtime"
	"strings"
	"time"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/stabey/carben/internal/uitext"
)

// WSL runs scripts inside a local WSL distribution on Windows via wsl.exe.
// Distro is a distribution name (e.g. "Ubuntu") or "user@distro", checked
// by config.Node.Validate.
type WSL struct {
	Distro string
}

func wslArgs(spec string) []string {
	distro, user := spec, ""
	if u, d, ok := strings.Cut(spec, "@"); ok {
		user, distro = u, d
	}
	args := []string{"-d", distro}
	if user != "" {
		args = append(args, "-u", user)
	}
	return append(args, "--cd", "~", "--exec", "sh", "-s")
}

func (w WSL) Run(ctx context.Context, script string, stdout io.Writer, done <-chan struct{}) error {
	cmd := exec.CommandContext(ctx, "wsl.exe", wslArgs(w.Distro)...)
	cmd.Env = append(os.Environ(), "WSL_UTF8=1")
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
	if errors.Is(err, exec.ErrNotFound) {
		return errors.New(uitext.Pick("找不到 wsl.exe：请先在 Windows 上安装 WSL", "wsl.exe not found. Install WSL on Windows first."))
	}
	msg := strings.TrimSpace(decodeWSLText(stderr.Bytes()))
	if msg != "" {
		return fmt.Errorf("WSL %s：%s", w.Distro, lastLine(msg))
	}
	return fmt.Errorf("WSL %s: %w", w.Distro, err)
}

var wslDistroNameRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.+-]{0,127}$`)

// WSLDistros returns the installed WSL distributions on Windows (default
// first), excluding Docker Desktop's internal distributions. On other
// platforms, or when WSL is unavailable, it returns an empty slice.
func WSLDistros(ctx context.Context) []string {
	if runtime.GOOS != "windows" {
		return []string{}
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "wsl.exe", "--list", "--quiet")
	cmd.Env = append(os.Environ(), "WSL_UTF8=1")
	hideWindow(cmd)
	out, err := cmd.Output()
	if err != nil {
		return []string{}
	}
	return parseWSLDistros(out)
}

func parseWSLDistros(b []byte) []string {
	text := decodeWSLText(b)
	seen := map[string]bool{}
	out := []string{}
	for _, line := range strings.Split(text, "\n") {
		name := strings.TrimSpace(strings.TrimSuffix(line, "\r"))
		if name == "" || !wslDistroNameRE.MatchString(name) {
			continue
		}
		low := strings.ToLower(name)
		if low == "docker-desktop" || low == "docker-desktop-data" || seen[low] {
			continue
		}
		seen[low] = true
		out = append(out, name)
	}
	return out
}

// decodeWSLText decodes text written by wsl.exe itself (such as --list or
// error messages), which is UTF-16LE on older Windows builds unless WSL_UTF8=1
// is honored.
func decodeWSLText(b []byte) string {
	if len(b) == 0 {
		return ""
	}
	if len(b) >= 2 && b[0] == 0xff && b[1] == 0xfe {
		return decodeUTF16LE(b[2:])
	}
	if len(b) >= 2 && len(b)%2 == 0 && (bytes.IndexByte(b, 0) >= 0 || !utf8.Valid(b)) {
		return decodeUTF16LE(b)
	}
	return strings.TrimPrefix(string(bytes.ReplaceAll(b, []byte{0}, nil)), "\ufeff")
}

func decodeUTF16LE(b []byte) string {
	n := len(b) / 2
	u := make([]uint16, n)
	for i := range n {
		u[i] = binary.LittleEndian.Uint16(b[i*2:])
	}
	return strings.TrimPrefix(string(utf16.Decode(u)), "\ufeff")
}
