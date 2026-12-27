package supervisor

import (
	"bufio"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"os"
	"strings"
	"syscall"
	"time"
)

// EgressDenied probes the two destinations the DOCKER-USER filter must deny (API.md §8): the
// link-local metadata address and the workspace's default gateway (the host). A TCP connect that
// times out or is unreachable means denied; a connection or a refusal means the host answered,
// so the filter is not in force. An unknown gateway is not denied (fail closed).
func EgressDenied() bool {
	if !ipv6Disabled() {
		return false // the filter is IPv4-only: an IPv6 path would be unfiltered
	}
	gw, err := defaultGateway()
	if err != nil {
		return false
	}
	for _, target := range []string{"169.254.169.254:80", net.JoinHostPort(gw, "80")} {
		if !connectDenied(target, 1500*time.Millisecond) {
			return false
		}
	}
	return true
}

func connectDenied(target string, timeout time.Duration) bool {
	c, err := net.DialTimeout("tcp", target, timeout)
	if err == nil {
		_ = c.Close()
		return false // reachable
	}
	var ne net.Error
	if errors.As(err, &ne) && ne.Timeout() {
		return true // DROP → no answer
	}
	if errors.Is(err, syscall.ENETUNREACH) || errors.Is(err, syscall.EHOSTUNREACH) ||
		errors.Is(err, syscall.EACCES) || errors.Is(err, syscall.EPERM) {
		return true // REJECT or no route
	}
	return false // ECONNREFUSED and anything else: the host is there
}

// ipv6Disabled: net.ipv6.conf.all.disable_ipv6 == 1 (compose sysctl), or no IPv6 in this kernel.
func ipv6Disabled() bool {
	b, err := os.ReadFile("/proc/sys/net/ipv6/conf/all/disable_ipv6")
	if err != nil {
		return os.IsNotExist(err)
	}
	return strings.TrimSpace(string(b)) == "1"
}

// defaultGateway reads the IPv4 default route from /proc/net/route (little-endian hex).
func defaultGateway() (string, error) {
	f, err := os.Open("/proc/net/route")
	if err != nil {
		return "", err
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		fields := strings.Fields(sc.Text())
		if len(fields) < 3 || fields[1] != "00000000" {
			continue
		}
		b, err := hex.DecodeString(fields[2])
		if err != nil || len(b) != 4 {
			continue
		}
		return fmt.Sprintf("%d.%d.%d.%d", b[3], b[2], b[1], b[0]), nil
	}
	return "", errors.New("no default route")
}
