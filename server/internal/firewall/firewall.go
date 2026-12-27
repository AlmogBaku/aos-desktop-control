// Package firewall keeps the browsers' containers away from everything private: this host, its
// networks, the tailnet and each other. It needs iptables, and the permission to change it.
package firewall

import (
	"context"
	_ "embed"
	"fmt"
	"os/exec"
	"strings"
)

//go:embed apply.sh
var script string

// Apply puts the rules in place, when they are not there.
func Apply(ctx context.Context) error {
	sh := exec.CommandContext(ctx, "/bin/sh")
	sh.Stdin = strings.NewReader(script)
	if out, err := sh.CombinedOutput(); err != nil {
		return fmt.Errorf("the firewall for the browsers: %w: %s", err, strings.TrimSpace(string(out)))
	}
	return nil
}
