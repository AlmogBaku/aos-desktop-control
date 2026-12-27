// Command aos-recorder is the recording proxy for the browser-based workspace
// console. It serves a single listener on 127.0.0.1:<AOS_DESKTOP_PORT> with
// all /desktop/* routes: the WS↔RFB relay, recording controls, screenshot, and
// healthz.
package main

import (
	"fmt"
	"os"

	"github.com/AlmogBaku/aos-desktop/recorder/internal/export"
)

func main() {
	Exporter = export.Run
	if err := newRootCmd().Execute(); err != nil {
		fmt.Fprintln(os.Stderr, "aos-recorder:", err)
		os.Exit(1)
	}
}
