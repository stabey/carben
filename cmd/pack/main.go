// Command pack makes Carben's portable package for a platform: a zip of a
// Carben folder that holds the app, the command-line tool in bin and a
// README and license notices. The app creates data on first launch.
//
//	go run ./cmd/pack                          # this machine's platform
//	go run ./cmd/pack -platform windows/amd64
//
// It writes build/carben-<version>-<os>-<arch>.zip. Run it from the
// repository's root.
package main

import (
	"archive/zip"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

func main() {
	platform := flag.String("platform", runtime.GOOS+"/"+runtime.GOARCH, "the platform to pack for, os/arch")
	flag.Parse()
	log.SetFlags(0)
	goos, goarch, ok := strings.Cut(*platform, "/")
	if !ok {
		log.Fatalf("pack: platform %q is not os/arch", *platform)
	}
	version, err := readVersion("mygo.json")
	if err != nil {
		log.Fatal(err)
	}

	// The app, built by mygo without its installers.
	run(nil, "go", "tool", "mygo", "build", "-skip-installer", "-skip-dmg", "-platform", *platform)
	built := filepath.Join("build", goos+"-"+goarch)
	work := filepath.Join("build", "portable", goos+"-"+goarch)
	stage := filepath.Join(work, "Carben")
	if err := os.RemoveAll(work); err != nil {
		log.Fatal(err)
	}
	if goos == "darwin" {
		err = copyTree(filepath.Join(built, "Carben.app"), filepath.Join(stage, "Carben.app"))
	} else {
		err = copyListed(built, stage)
	}
	if err != nil {
		log.Fatal(err)
	}

	// The command-line tool, which reads the data folder of the folder above it.
	tool := filepath.Join(stage, "bin", "carben")
	if goos == "windows" {
		tool += ".exe"
	}
	run([]string{"GOOS=" + goos, "GOARCH=" + goarch, "CGO_ENABLED=0"},
		"go", "build", "-trimpath", "-ldflags", "-s -w -X github.com/stabey/carben/internal/paths.cliRoot=..", "-o", tool, "./cmd/carben")

	for _, name := range []string{"LICENSE", "THIRD_PARTY_NOTICES.txt"} {
		if err := copyTree(name, filepath.Join(stage, name)); err != nil {
			log.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(stage, "README.txt"), []byte(readme(version, goos)), 0o644); err != nil {
		log.Fatal(err)
	}
	out := filepath.Join("build", fmt.Sprintf("carben-%s-%s-%s.zip", version, goos, goarch))
	if err := zipDir(work, out); err != nil {
		log.Fatal(err)
	}
	fmt.Println(out)
}

func readVersion(path string) (string, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	var c struct {
		Version string `json:"version"`
	}
	if err := json.Unmarshal(b, &c); err != nil || c.Version == "" {
		return "", fmt.Errorf("pack: no version in %s: %v", path, err)
	}
	return c.Version, nil
}

func run(env []string, name string, args ...string) {
	cmd := exec.Command(name, args...)
	cmd.Env = append(os.Environ(), env...)
	cmd.Stdout, cmd.Stderr = os.Stderr, os.Stderr
	if err := cmd.Run(); err != nil {
		log.Fatalf("pack: %s %s: %v", name, strings.Join(args, " "), err)
	}
}

// copyListed copies the files of the app that mygo built in dir, which it
// lists in .mygo-files, into the folder to.
func copyListed(dir, to string) error {
	b, err := os.ReadFile(filepath.Join(dir, ".mygo-files"))
	if err != nil {
		return err
	}
	for _, name := range strings.Fields(string(b)) {
		if err := copyTree(filepath.Join(dir, name), filepath.Join(to, name)); err != nil {
			return err
		}
	}
	return nil
}

// copyTree copies a file or a directory, keeping modes and symbolic links,
// as an app bundle needs.
func copyTree(from, to string) error {
	return filepath.WalkDir(from, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(from, p)
		dst := filepath.Join(to, rel)
		info, err := os.Lstat(p)
		if err != nil {
			return err
		}
		switch {
		case info.Mode()&fs.ModeSymlink != 0:
			target, err := os.Readlink(p)
			if err != nil {
				return err
			}
			return os.Symlink(target, dst)
		case info.IsDir():
			return os.MkdirAll(dst, info.Mode().Perm()|0o700)
		}
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			return err
		}
		in, err := os.Open(p)
		if err != nil {
			return err
		}
		defer in.Close()
		out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, info.Mode().Perm())
		if err != nil {
			return err
		}
		if _, err := io.Copy(out, in); err != nil {
			out.Close()
			return err
		}
		return out.Close()
	})
}

// zipDir writes the contents of dir to the zip archive out, keeping modes,
// so that the app stays executable, and symbolic links.
func zipDir(dir, out string) error {
	f, err := os.Create(out)
	if err != nil {
		return err
	}
	zw := zip.NewWriter(f)
	err = filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || p == dir {
			return err
		}
		info, err := os.Lstat(p)
		if err != nil {
			return err
		}
		h, err := zip.FileInfoHeader(info)
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(dir, p)
		h.Name = filepath.ToSlash(rel)
		if info.IsDir() {
			h.Name += "/"
		} else {
			h.Method = zip.Deflate
		}
		w, err := zw.CreateHeader(h)
		if err != nil || info.IsDir() {
			return err
		}
		if info.Mode()&fs.ModeSymlink != 0 {
			target, err := os.Readlink(p)
			if err != nil {
				return err
			}
			_, err = io.WriteString(w, filepath.ToSlash(target))
			return err
		}
		in, err := os.Open(p)
		if err != nil {
			return err
		}
		defer in.Close()
		_, err = io.Copy(w, in)
		return err
	})
	if cerr := zw.Close(); err == nil {
		err = cerr
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	return err
}

func readme(version, goos string) string {
	app, tool := "Carben.exe", `.\bin\carben.exe`
	if goos == "darwin" {
		app, tool = "Carben.app", "./bin/carben"
	} else if goos != "windows" {
		app, tool = "carben", "./bin/carben"
	}
	s := fmt.Sprintf(`Carben %s

Extract the complete ZIP to a private, writable folder and open %[2]s.
The data folder contains indexed conversations and copies of remote sessions.
Only share a fresh ZIP. See LICENSE and THIRD_PARTY_NOTICES.txt.

请完整解压到只有自己能访问、可写的目录，再打开 %[2]s。
默认的 data 文件夹保存索引、节点设置、会话镜像和日志。
索引含有会话正文，镜像含有会话文件副本。分享时请使用新构建的 ZIP。

命令行工具和应用共用索引。搜索示例 / CLI search example
  %[3]s search "sqlite"
`, version, app, tool)
	if goos == "darwin" {
		s += `
If macOS blocks the app, verify the source and review Apple's guidance.
如果 macOS 拦截应用，请先确认来源可信，再参阅 Apple 的说明。
https://support.apple.com/102445
`
	}
	if goos == "windows" {
		s = strings.ReplaceAll(s, "\n", "\r\n")
	}
	return s
}
