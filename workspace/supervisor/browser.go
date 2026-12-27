package supervisor

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// BrowserCtl owns the browser lifecycle inside the workspace (API.md §4, spike 0a findings).
// The supervisor runs as uid 0 with a six-capability bounding set; the browser runs as
// BrowserUID with no capabilities, an env allowlist, its own tmpfs HOME and a per-lease profile.
type BrowserCtl struct {
	Camoufox   string // /opt/camoufox/camoufox
	ConfigPath string // full CAMOU_CONFIG JSON (a fingerprint profile, not a secret)
	Display    string // :1
	Home       string // /home/browser (tmpfs, browser-owned)
	BrowserUID uint32
	BrowserGID uint32
	StartURL   string
	// Directories wiped at reset besides HOME.
	TmpDirs   []string // /tmp, /dev/shm, /run/aos (except sockets we own)
	KeepPaths []string // paths inside the wiped dirs that must survive (mount points, our sockets)
	// EgressProbe reports whether egress to the metadata address and the gateway is denied;
	// nil → the real probe (egress.go). Tests inject a stub.
	EgressProbe func() bool

	cmd *exec.Cmd
}

var forbiddenEnv = []string{"MOZ_DISABLE_CONTENT_SANDBOX", "MOZ_DISABLE_GMP_SANDBOX", "MOZ_SANDBOX_LOGGING"}

func (b *BrowserCtl) profileDir() string { return filepath.Join(b.Home, "profile") }

// Start launches Camoufox headed as the browser uid with a fresh profile dir.
func (b *BrowserCtl) Start() error {
	if b.cmd != nil {
		return fmt.Errorf("browser already running")
	}
	config, err := os.ReadFile(b.ConfigPath)
	if err != nil {
		return fmt.Errorf("camoufox config: %w", err)
	}
	if !json.Valid(config) || strings.TrimSpace(string(config)) == "{}" {
		return fmt.Errorf("camoufox config must be a complete fingerprint object")
	}
	if err := b.prepareHome(); err != nil {
		return err
	}
	args := []string{"--profile", b.profileDir(), "--no-remote", "--new-instance"}
	if b.StartURL != "" {
		args = append(args, b.StartURL)
	}
	for _, a := range args {
		for _, bad := range []string{"-juggler", "-marionette", "--start-debugger-server", "--remote-debugging-port"} {
			if a == bad {
				return fmt.Errorf("forbidden browser flag")
			}
		}
	}
	cmd := exec.Command(b.Camoufox, args...)
	cmd.Env = []string{ // allowlist only (D8); nothing inherited
		"DISPLAY=" + b.Display,
		"HOME=" + b.Home,
		"USER=browser",
		"PATH=/usr/bin:/bin",
		"LD_LIBRARY_PATH=" + filepath.Dir(b.Camoufox),
		"MOZ_APP_NAME=camoufox",
		"CAMOU_CONFIG=" + strings.TrimSpace(string(config)),
		"XDG_RUNTIME_DIR=" + filepath.Join(b.Home, ".run"),
	}
	for _, e := range cmd.Env {
		for _, bad := range forbiddenEnv {
			if strings.HasPrefix(e, bad+"=") {
				return fmt.Errorf("forbidden env")
			}
		}
	}
	cmd.Dir = b.Home
	cmd.SysProcAttr = &syscall.SysProcAttr{
		Credential:  &syscall.Credential{Uid: b.BrowserUID, Gid: b.BrowserGID, Groups: []uint32{}, NoSetGroups: false},
		Setpgid:     true,
		AmbientCaps: nil,
	}
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("start browser: %w", err)
	}
	b.cmd = cmd
	go func() { _ = cmd.Wait() }()
	return nil
}

// prepareHome (re)creates the browser HOME layout with the right owner; HOME itself is a tmpfs
// mount the container provides.
func (b *BrowserCtl) prepareHome() error {
	for _, d := range []string{b.profileDir(), filepath.Join(b.profileDir(), "cache"), filepath.Join(b.Home, ".run")} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			return err
		}
		if err := os.Chown(d, int(b.BrowserUID), int(b.BrowserGID)); err != nil {
			return err
		}
	}
	return os.Chown(b.Home, int(b.BrowserUID), int(b.BrowserGID))
}

// Kill terminates the browser process group and waits until no process runs as the browser uid.
func (b *BrowserCtl) Kill(timeout time.Duration) int {
	if b.cmd != nil && b.cmd.Process != nil {
		_ = syscall.Kill(-b.cmd.Process.Pid, syscall.SIGTERM)
	}
	deadline := time.Now().Add(timeout)
	for {
		n := b.procsOfUID()
		if n == 0 {
			b.cmd = nil
			return 0
		}
		if time.Now().After(deadline) {
			for _, pid := range b.pidsOfUID() {
				_ = syscall.Kill(pid, syscall.SIGKILL)
			}
			time.Sleep(200 * time.Millisecond)
			b.cmd = nil
			return b.procsOfUID()
		}
		time.Sleep(100 * time.Millisecond)
	}
}

func (b *BrowserCtl) procsOfUID() int { return len(b.pidsOfUID()) }

// pidsOfUID scans /proc for processes whose real uid is the browser uid.
func (b *BrowserCtl) pidsOfUID() []int {
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return nil
	}
	var pids []int
	for _, e := range entries {
		pid, err := strconv.Atoi(e.Name())
		if err != nil {
			continue
		}
		f, err := os.Open(filepath.Join("/proc", e.Name(), "status"))
		if err != nil {
			continue
		}
		sc := bufio.NewScanner(f)
		for sc.Scan() {
			line := sc.Text()
			if strings.HasPrefix(line, "State:") && strings.Contains(line, "Z") {
				break // a zombie holds no memory, files or sockets: it is a table entry awaiting reap, not a process
			}
			if strings.HasPrefix(line, "Uid:") {
				fields := strings.Fields(line)
				if len(fields) > 1 && fields[1] == strconv.Itoa(int(b.BrowserUID)) {
					pids = append(pids, pid)
				}
				break
			}
		}
		f.Close()
	}
	return pids
}

// wipeDir removes everything under dir except mount points and KeepPaths. Returns true when
// nothing but keep-paths remains.
func (b *BrowserCtl) wipeDir(dir string) bool {
	keep := map[string]bool{}
	for _, k := range b.KeepPaths {
		keep[filepath.Clean(k)] = true
	}
	mounts := mountPoints()
	entries, err := os.ReadDir(dir)
	if err != nil {
		return false
	}
	ok := true
	for _, e := range entries {
		p := filepath.Join(dir, e.Name())
		if keep[p] || mounts[p] {
			continue
		}
		if err := os.RemoveAll(p); err != nil {
			ok = false
		}
	}
	entries, _ = os.ReadDir(dir)
	for _, e := range entries {
		p := filepath.Join(dir, e.Name())
		if !keep[p] && !mounts[p] {
			ok = false
		}
		// a kept (non-mount) path must not shelter browser-owned state across leases
		if keep[p] && !mounts[p] && b.hasBrowserOwned(p) {
			ok = false
		}
	}
	return ok
}

func (b *BrowserCtl) hasBrowserOwned(root string) bool {
	found := false
	_ = filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil || found {
			return nil
		}
		if info, e := d.Info(); e == nil {
			if st, ok := info.Sys().(*syscall.Stat_t); ok && st.Uid == b.BrowserUID {
				found = true
			}
		}
		return nil
	})
	return found
}

func mountPoints() map[string]bool {
	m := map[string]bool{}
	f, err := os.Open("/proc/self/mountinfo")
	if err != nil {
		return m
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		fields := strings.Fields(sc.Text())
		if len(fields) > 4 {
			m[fields[4]] = true
		}
	}
	return m
}

// foreignFiles counts files owned by the browser uid outside HOME and the tmp dirs (one filesystem).
func (b *BrowserCtl) foreignFiles() int {
	allowed := append([]string{b.Home}, b.TmpDirs...)
	count := 0
	rootDev := devOf("/")
	_ = filepath.WalkDir("/", func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		for _, a := range allowed {
			if path == a || strings.HasPrefix(path, a+"/") {
				return filepath.SkipDir
			}
		}
		if path == "/proc" || path == "/sys" || path == "/dev" {
			return filepath.SkipDir
		}
		info, err := d.Info()
		if err != nil {
			return nil
		}
		if st, ok := info.Sys().(*syscall.Stat_t); ok {
			if d.IsDir() && st.Dev != rootDev && path != "/" {
				return filepath.SkipDir // another filesystem (mount)
			}
			if st.Uid == b.BrowserUID {
				count++
			}
		}
		return nil
	})
	return count
}

func devOf(p string) uint64 {
	var st syscall.Stat_t
	if err := syscall.Stat(p, &st); err != nil {
		return 0
	}
	return uint64(st.Dev)
}

// runAsBrowser runs a short helper (xsel, openbox --restart) as the browser uid on the display.
func (b *BrowserCtl) runAsBrowser(timeout time.Duration, name string, args ...string) bool {
	cmd := exec.Command(name, args...)
	cmd.Env = []string{"DISPLAY=" + b.Display, "HOME=" + b.Home, "PATH=/usr/bin:/bin"}
	cmd.SysProcAttr = &syscall.SysProcAttr{Credential: &syscall.Credential{Uid: b.BrowserUID, Gid: b.BrowserGID, Groups: []uint32{}}}
	done := make(chan error, 1)
	if err := cmd.Start(); err != nil {
		return false
	}
	go func() { done <- cmd.Wait() }()
	select {
	case err := <-done:
		return err == nil
	case <-time.After(timeout):
		_ = cmd.Process.Kill()
		return false
	}
}

// Reset kills the browser, wipes its state and returns the §4 report. The caller decides
// free vs broken with ResetReport.Clean().
func (b *BrowserCtl) Reset(captureIdle bool) ResetReport {
	r := ResetReport{CaptureIdle: captureIdle}
	r.BrowserProcs = b.Kill(5 * time.Second)
	r.ClipboardCleared = b.runAsBrowser(3*time.Second, "xsel", "--clear", "--clipboard", "--primary")
	r.ProfileWiped = os.RemoveAll(b.profileDir()) == nil
	if _, err := os.Stat(b.profileDir()); err == nil {
		r.ProfileWiped = false
	}
	r.HomeWiped = b.wipeDir(b.Home)
	r.TmpWiped, r.ShmWiped, r.RunAosWiped = true, true, true
	for _, d := range b.TmpDirs {
		ok := b.wipeDir(d)
		switch {
		case d == "/tmp":
			r.TmpWiped = ok
		case d == "/dev/shm":
			r.ShmWiped = ok
		default:
			r.RunAosWiped = r.RunAosWiped && ok
		}
	}
	r.OpenboxRestarted = b.StartOpenbox()
	r.ForeignFiles = b.foreignFiles()
	probe := b.EgressProbe
	if probe == nil {
		probe = EgressDenied
	}
	r.EgressDenied = probe()
	return r
}

// StartOpenbox launches a fresh window manager as the browser uid. Reset kills every process of
// that uid (openbox included, so a browser that tampered with its window manager cannot keep it),
// then starts a new one; `openbox --restart` would need a survivor. True when it is still alive
// after a short grace period. The supervisor reaps it via Wait.
func (b *BrowserCtl) StartOpenbox() bool {
	cmd := exec.Command("openbox")
	cmd.Env = []string{"DISPLAY=" + b.Display, "HOME=" + b.Home, "PATH=/usr/bin:/bin", "DBUS_SESSION_BUS_ADDRESS=disabled:"}
	cmd.SysProcAttr = &syscall.SysProcAttr{Credential: &syscall.Credential{Uid: b.BrowserUID, Gid: b.BrowserGID, Groups: []uint32{}}, Setpgid: true}
	if err := cmd.Start(); err != nil {
		return false
	}
	exited := make(chan error, 1)
	go func() { exited <- cmd.Wait() }()
	select {
	case <-exited:
		return false // died at once: no display, bad env, or a binary that is not openbox
	case <-time.After(500 * time.Millisecond):
		return true
	}
}
