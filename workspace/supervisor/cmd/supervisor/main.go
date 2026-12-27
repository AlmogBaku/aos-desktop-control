// aos-desktop workspace supervisor (API.md §4). Runs as uid 0 inside a capped container.
package main

import (
	"flag"
	"log"
	"os"
	"path/filepath"

	sup "github.com/AlmogBaku/aos-desktop/workspace/supervisor"
)

func main() {
	shared := flag.String("shared", "/run/aos/shared", "per-workspace shared volume (workspace.sock, rfb.sock)")
	shimSock := flag.String("shim-sock", "/run/aos/shim.sock", "shim socket path")
	browserUID := flag.Uint("browser-uid", 10002, "browser uid")
	browserGID := flag.Uint("browser-gid", 10002, "browser gid")
	recorderUID := flag.Uint("recorder-uid", 10001, "recorder uid (SO_PEERCRED on workspace.sock)")
	sockGID := flag.Int("sock-gid", 10010, "aos-desktop gid for workspace.sock")
	home := flag.String("browser-home", "/home/browser", "browser HOME (tmpfs)")
	camoufox := flag.String("camoufox", "/opt/camoufox/camoufox", "camoufox binary")
	display := flag.String("display", ":1", "X display")
	config := flag.String("config", "/opt/aos/camou-config.json", "CAMOU_CONFIG fingerprint profile")
	startURL := flag.String("start-url", "", "optional start URL")
	_ = flag.String("xpi", "/opt/aos/recorder.xpi", "extension XPI path (installed by policies.json; informational)")
	_ = flag.String("nm-name", "aos_desktop_recorder", "native-messaging host name (manifest is a read-only mount; informational)")
	_ = flag.String("shim", "/opt/aos/shim", "shim binary path (informational)")
	flag.Parse()

	if os.Geteuid() != 0 {
		log.Fatal("supervisor must run as uid 0 inside the capped container (kills/wipes the browser uid's state)")
	}
	// API.md §4: uid 0 is acceptable only under the six-capability bounding set. Refuse anything wider.
	if err := sup.CheckBoundingSet(); err != nil {
		log.Fatal(err)
	}
	b := &sup.BrowserCtl{
		Camoufox: *camoufox, ConfigPath: *config, Display: *display, Home: *home,
		BrowserUID: uint32(*browserUID), BrowserGID: uint32(*browserGID), StartURL: *startURL,
		TmpDirs: []string{"/tmp", "/dev/shm", filepath.Dir(*shimSock)},
		// .camoufox is the root-owned parent of the read-only NM manifest mount: kept (and verified
		// free of browser-owned files); the mount itself is skipped as a mount point.
		KeepPaths: []string{*shimSock, *shared, filepath.Join(*home, ".camoufox")},
	}
	s := sup.NewServer(sup.NewMachine(), b)
	s.WorkspaceSock = filepath.Join(*shared, "workspace.sock")
	s.ShimSock = *shimSock
	if *recorderUID == 0 || *browserUID == 0 || *recorderUID == *browserUID {
		log.Fatal("recorder uid and browser uid must be distinct and non-zero (D8 identity boundary)")
	}
	s.RecorderUID = uint32(*recorderUID)
	s.BrowserUID = uint32(*browserUID)
	s.SockGID = *sockGID
	s.BrowserGID = int(*browserGID)
	log.Printf("supervisor: listening %s and %s", s.WorkspaceSock, s.ShimSock)
	// The supervisor owns the window manager: started here and after every reset, reaped via Wait.
	if !b.StartOpenbox() {
		log.Printf("openbox did not start")
	}
	if err := s.ListenAndServe(); err != nil {
		log.Fatal(err)
	}
}
