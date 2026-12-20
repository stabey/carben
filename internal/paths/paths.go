// Package paths names Carben's own files and finds where they live.
//
// Carben ships as a portable folder: the app, bin/carben and a data folder
// beside them that holds everything Carben writes, so that the folder can be
// moved, copied or deleted whole.
package paths

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/stabey/carben/internal/uitext"
)

// AppName is the app's name.
const AppName = "Carben"

// DataFolder is the folder of the portable folder that holds Carben's data.
const DataFolder = "data"

// EnvData names the environment variable that, when set, is the data
// directory, in place of the one Carben would choose.
const EnvData = "CARBEN_DATA"

// cliRoot is set when the command-line tool is built for the portable
// folder, to the folder's path relative to the tool's directory: ".." for
// bin/carben. cmd/pack sets it with -ldflags -X.
var cliRoot string

// PortableRoot returns the portable folder of the app whose executable is
// exe: the folder that holds Carben.exe, or Carben.app on macOS.
func PortableRoot(exe string) string {
	dir := filepath.Dir(exe)
	// Carben.app/Contents/MacOS/Carben
	if contents := filepath.Dir(dir); filepath.Base(dir) == "MacOS" && filepath.Base(contents) == "Contents" {
		if bundle := filepath.Dir(contents); strings.HasSuffix(bundle, ".app") {
			return filepath.Dir(bundle)
		}
	}
	return dir
}

// AppData returns the data directory of the packaged app run from exe:
// CARBEN_DATA when it is set, otherwise the data folder beside the app.
func AppData(exe string, getenv func(string) string) string {
	if d := getenv(EnvData); d != "" {
		return d
	}
	return filepath.Join(PortableRoot(exe), DataFolder)
}

// CLIData returns the data directory of the command-line tool run from exe:
// CARBEN_DATA when it is set; the data folder of the portable folder it was
// built for; otherwise, run from source, the directory of the app that
// `mygo dev` runs, so that both read the same index.
func CLIData(exe string, getenv func(string) string) (string, error) {
	if d := getenv(EnvData); d != "" {
		return d, nil
	}
	if cliRoot != "" {
		return filepath.Join(filepath.Dir(exe), cliRoot, DataFolder), nil
	}
	base, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(base, AppName+" Dev"), nil
}

// CheckWritable makes dir if it is missing and reports, with what to do
// about it, when Carben cannot write there: on macOS, an app opened from a
// download may run from a read-only copy (App Translocation).
// Elsewhere the folder may be one only
// administrators can write to.
func CheckWritable(dir string) error {
	err := os.MkdirAll(dir, 0o700)
	if err == nil {
		var f *os.File
		if f, err = os.CreateTemp(dir, ".write-test-*"); err == nil {
			f.Close()
			os.Remove(f.Name())
			return nil
		}
	}
	return writeError{dir, err}
}

// The UI language becomes available after the portable folder check.
type writeError struct {
	dir   string
	cause error
}

func (e writeError) Error() string {
	if strings.Contains(filepath.ToSlash(e.dir), "/AppTranslocation/") {
		return uitext.Pick("macOS 正在从只读的临时位置运行 Carben。请先确认下载来源可信，再用访达将 Carben.app 移到可写目录，或设置 CARBEN_DATA 指定私有的可写目录", "macOS is running Carben from a read-only location. Verify the download, then move Carben.app to a writable folder in Finder or set CARBEN_DATA to a private writable folder.")
	}
	return fmt.Sprintf(uitext.Pick("Carben 的数据放在它旁边的 %s 文件夹里，但这里不能写入（%v）。请把整个 Carben 文件夹移到可以写入的位置再打开", "Carben cannot write to its adjacent %s folder (%v). Move the entire Carben folder to a writable location and reopen it."), DataFolder, e.cause)
}

// Database returns the path of the index in dir.
func Database(dir string) string { return filepath.Join(dir, "carben.db") }

// Pricing returns the path of the downloaded model pricing cache in dir.
func Pricing(dir string) string { return filepath.Join(dir, "prices.json") }

// Logs returns the directory of the log files in dir.
func Logs(dir string) string { return filepath.Join(dir, "logs") }
