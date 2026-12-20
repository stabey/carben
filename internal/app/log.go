package app

import (
	"io"
	"log"
	"os"
	"path/filepath"
)

// maxLog is how large carben.log grows before it is kept as carben.old.log
// and a new one started, when the app starts.
const maxLog = 1 << 20

// OpenLog makes the standard logger, which mygo writes to as well, append to
// carben.log in dir: a packaged app has no console to write to.
func OpenLog(dir string) (io.Closer, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	p := filepath.Join(dir, "carben.log")
	if st, err := os.Stat(p); err == nil && st.Size() > maxLog {
		os.Rename(p, filepath.Join(dir, "carben.old.log"))
	}
	f, err := os.OpenFile(p, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return nil, err
	}
	log.SetOutput(f)
	return f, nil
}
