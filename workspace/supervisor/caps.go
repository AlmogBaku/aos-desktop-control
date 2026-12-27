package supervisor

import (
	"bufio"
	"fmt"
	"os"
	"strconv"
	"strings"
)

// Allowed bounding set for the supervisor (API.md §4): CHOWN(0) DAC_OVERRIDE(1) FOWNER(3) KILL(5)
// SETGID(6) SETUID(7).
const allowedCapBnd = uint64(1<<0 | 1<<1 | 1<<3 | 1<<5 | 1<<6 | 1<<7)

// CheckBoundingSet refuses to run when /proc/self/status CapBnd is wider than the allowed set.
func CheckBoundingSet() error {
	f, err := os.Open("/proc/self/status")
	if err != nil {
		return err
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := sc.Text()
		if !strings.HasPrefix(line, "CapBnd:") {
			continue
		}
		v, err := strconv.ParseUint(strings.TrimSpace(strings.TrimPrefix(line, "CapBnd:")), 16, 64)
		if err != nil {
			return err
		}
		if v&^allowedCapBnd != 0 {
			return fmt.Errorf("bounding set %016x wider than allowed %016x: run in the capped container", v, allowedCapBnd)
		}
		return nil
	}
	return fmt.Errorf("CapBnd not found")
}
