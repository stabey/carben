// Package resume builds the command that brings a user back into a session.
//
// The command is made only from a template and indexed metadata (the
// session id and its working directory), never from a conversation's text.
package resume

import (
	"strings"
)

// Shell is the shell the user will paste the command into.
type Shell int

const (
	POSIX      Shell = iota // sh, bash, zsh, fish
	PowerShell              // Windows PowerShell and pwsh
)

// Target says where a session lives.
type Target struct {
	Args      []string // the agent's resume command, e.g. omp --resume <id>
	Workspace string   // directory to run it in; empty to stay put
	SSH       string   // ssh alias of the machine, empty for this one
	WSL       string   // local WSL distribution on Windows (distro or user@distro)
}

// Command returns the line to paste into shell.
func Command(t Target, shell Shell) string {
	if t.WSL != "" {
		return wslCommand(t, shell)
	}
	if t.SSH == "" {
		return local(t, shell)
	}
	// The remote side is always a POSIX shell; the local one runs ssh.
	remote := local(Target{Args: t.Args, Workspace: t.Workspace}, POSIX)
	return "ssh -t " + Quote(t.SSH, shell) + " " + Quote(remote, shell)
}

func wslCommand(t Target, shell Shell) string {
	distro, user := t.WSL, ""
	if u, d, ok := strings.Cut(t.WSL, "@"); ok {
		user, distro = u, d
	}
	parts := []string{"wsl", "-d", Quote(distro, shell)}
	if user != "" {
		parts = append(parts, "-u", Quote(user, shell))
	}
	if t.Workspace != "" {
		parts = append(parts, "--cd", Quote(t.Workspace, shell))
	} else {
		parts = append(parts, "--cd", "'~'")
	}
	parts = append(parts, "--")
	for _, a := range t.Args {
		parts = append(parts, Quote(Quote(a, POSIX), shell))
	}
	return strings.Join(parts, " ")
}

func local(t Target, shell Shell) string {
	args := make([]string, len(t.Args))
	for i, a := range t.Args {
		args[i] = Quote(a, shell)
	}
	cmd := strings.Join(args, " ")
	if t.Workspace == "" {
		return cmd
	}
	if shell == PowerShell {
		return "Set-Location -LiteralPath " + quotePS(t.Workspace) + "; " + cmd
	}
	return "cd " + quotePOSIX(t.Workspace) + " && " + cmd
}

// Quote quotes s for shell when it holds anything but plain characters.
func Quote(s string, shell Shell) string {
	if s != "" && plain(s) {
		return s
	}
	if shell == PowerShell {
		return quotePS(s)
	}
	return quotePOSIX(s)
}

func plain(s string) bool {
	for _, r := range s {
		ok := r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune("-_./:@%+=,", r)
		if !ok {
			return false
		}
	}
	return true
}

// quotePOSIX wraps s in single quotes; a single quote inside becomes '\”.
func quotePOSIX(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

// quotePS wraps s in single quotes; PowerShell doubles a single quote inside
// and takes the typographic ones as quotes too.
func quotePS(s string) string {
	r := strings.NewReplacer("'", "''", "\u2018", "\u2018\u2018", "\u2019", "\u2019\u2019", "\u201A", "\u201A\u201A", "\u201B", "\u201B\u201B")
	return "'" + r.Replace(s) + "'"
}
