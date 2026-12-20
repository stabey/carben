// Package sessions holds what the app and the command line both do with an
// indexed session beyond reading the store.
package sessions

import (
	"fmt"
	"strings"

	"github.com/stabey/carben/internal/agents"
	"github.com/stabey/carben/internal/config"
	"github.com/stabey/carben/internal/resume"
	"github.com/stabey/carben/internal/store"
)

// ResumeCommand returns the line that resumes s in shell. hosts maps a
// lowercase node name to its configured target; hosts it lacks are reached
// over ssh by their own name.
func ResumeCommand(s store.Session, shell resume.Shell, hosts map[string]config.Node) (string, error) {
	ag := agents.Get(s.Agent)
	if ag == nil {
		return "", fmt.Errorf("unknown agent %q", s.Agent)
	}
	t := resume.Target{Args: ag.Resume(s.NativeID), Workspace: s.Workspace}
	if len(t.Args) == 0 {
		return "", fmt.Errorf("%s has no supported resume command; open session %s in the original app", ag.Display(), s.NativeID)
	}
	if s.Host != "local" {
		if n, ok := hosts[strings.ToLower(s.Host)]; ok {
			t.SSH, t.WSL = n.SSH, n.WSL
		} else {
			t.SSH = s.Host
		}
	}
	return resume.Command(t, shell), nil
}
