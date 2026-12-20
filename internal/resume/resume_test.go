package resume

import "testing"

func TestCommand(t *testing.T) {
	args := []string{"omp", "--resume", "0001-abc"}
	cases := []struct {
		t     Target
		shell Shell
		want  string
	}{
		{Target{Args: args, Workspace: "/home/ada/proj"}, POSIX, `cd '/home/ada/proj' && omp --resume 0001-abc`},
		{Target{Args: args, Workspace: "/home/ada/my proj's"}, POSIX, `cd '/home/ada/my proj'\''s' && omp --resume 0001-abc`},
		{Target{Args: args, Workspace: `C:\Users\ada\项目 一`}, PowerShell, `Set-Location -LiteralPath 'C:\Users\ada\项目 一'; omp --resume 0001-abc`},
		{Target{Args: args, Workspace: `C:\it's`}, PowerShell, `Set-Location -LiteralPath 'C:\it''s'; omp --resume 0001-abc`},
		{Target{Args: args}, POSIX, `omp --resume 0001-abc`},
		{Target{Args: args, Workspace: "/srv/app", SSH: "gpu-a"}, POSIX, `ssh -t gpu-a 'cd '\''/srv/app'\'' && omp --resume 0001-abc'`},
		{Target{Args: args, Workspace: "/srv/app", SSH: "gpu-a"}, PowerShell, `ssh -t gpu-a 'cd ''/srv/app'' && omp --resume 0001-abc'`},
		{Target{Args: args, Workspace: "/home/ada/proj", WSL: "Ubuntu"}, PowerShell, `wsl -d Ubuntu --cd /home/ada/proj -- omp --resume 0001-abc`},
		{Target{Args: args, Workspace: "/home/ada/项目 '一'", WSL: "Ubuntu-24.04"}, PowerShell, `wsl -d Ubuntu-24.04 --cd '/home/ada/项目 ''一''' -- omp --resume 0001-abc`},
		{Target{Args: args, Workspace: "/home/ada/my proj's", WSL: "root@Ubuntu"}, POSIX, `wsl -d Ubuntu -u root --cd '/home/ada/my proj'\''s' -- omp --resume 0001-abc`},
		{Target{Args: args, WSL: "Ubuntu"}, PowerShell, `wsl -d Ubuntu --cd '~' -- omp --resume 0001-abc`},
		{Target{Args: []string{"x", "a;rm -rf ~"}, Workspace: "/home/ada/proj", WSL: "Ubuntu"}, PowerShell, `wsl -d Ubuntu --cd /home/ada/proj -- x '''a;rm -rf ~'''`},
		{Target{Args: []string{"x", "a;rm -rf ~"}, Workspace: "/home/ada/proj", WSL: "Ubuntu"}, POSIX, `wsl -d Ubuntu --cd /home/ada/proj -- x ''\''a;rm -rf ~'\'''`},
		{Target{Args: []string{"x", "a;rm -rf ~"}}, POSIX, `x 'a;rm -rf ~'`},
	}
	for _, c := range cases {
		if got := Command(c.t, c.shell); got != c.want {
			t.Errorf("Command(%+v, %d)\n got %s\nwant %s", c.t, c.shell, got, c.want)
		}
	}
}
