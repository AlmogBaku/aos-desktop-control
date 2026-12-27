package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
)

// consoleFlags are the deployment facts the console's capture notice states (API.md §3/§8). They
// are rendered into index.html at read time, never baked at build time.
type consoleFlags struct {
	RetentionDays int
}

// consoleLoader returns the ui://desktop/console body: the single-file console (ConsoleDir/
// index.html) with the __AOS_*__ placeholders replaced by HTML-escaped values.
func consoleLoader(dir string, f consoleFlags) func() (string, error) {
	return func() (string, error) {
		raw, err := os.ReadFile(filepath.Join(dir, "index.html"))
		if err != nil {
			return "", err
		}
		return string(renderIndex(raw, f)), nil
	}
}

func renderIndex(raw []byte, f consoleFlags) []byte {
	rep := strings.NewReplacer(
		"__AOS_RETENTION_DAYS__", strconv.Itoa(f.RetentionDays),
	)
	var b bytes.Buffer
	_, _ = rep.WriteString(&b, string(raw))
	return b.Bytes()
}

// freeBytes is the recordings volume's free space (API.md §4 disk quota).
func freeBytes(dir string) (uint64, error) {
	var st syscall.Statfs_t
	if err := syscall.Statfs(dir, &st); err != nil {
		return 0, err
	}
	return st.Bavail * uint64(st.Bsize), nil
}
