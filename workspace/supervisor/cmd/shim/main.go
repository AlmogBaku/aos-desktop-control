// aos-desktop native-messaging shim: stdio (4-byte LE length + JSON) ↔ shim.sock (JSON lines).
// Spawned by the browser as the browser uid; holds no state and no secret. API.md §4.
package main

import (
	"bufio"
	"encoding/binary"
	"io"
	"net"
	"os"
	"time"
)

const maxMsg = 16 * 1024

func main() {
	sock := os.Getenv("AOS_SHIM_SOCK")
	if sock == "" {
		sock = "/run/aos/shim.sock"
	}
	var conn net.Conn
	var err error
	for i := 0; i < 50; i++ {
		conn, err = net.DialTimeout("unix", sock, 2*time.Second)
		if err == nil {
			break
		}
		time.Sleep(200 * time.Millisecond)
	}
	if err != nil {
		os.Exit(2)
	}
	defer conn.Close()
	// socket → stdout (commands to the extension)
	go func() {
		sc := bufio.NewScanner(conn)
		sc.Buffer(make([]byte, 0, 4096), maxMsg+1)
		out := bufio.NewWriter(os.Stdout)
		for sc.Scan() {
			line := sc.Bytes()
			if len(line) == 0 || len(line) > maxMsg {
				continue
			}
			var hdr [4]byte
			binary.LittleEndian.PutUint32(hdr[:], uint32(len(line)))
			out.Write(hdr[:])
			out.Write(line)
			out.Flush()
		}
		os.Exit(0)
	}()
	// stdin → socket (records from the extension)
	in := bufio.NewReader(os.Stdin)
	for {
		var hdr [4]byte
		if _, err := io.ReadFull(in, hdr[:]); err != nil {
			return
		}
		n := binary.LittleEndian.Uint32(hdr[:])
		if n == 0 || n > maxMsg {
			// drain and drop oversize frames rather than desync
			if _, err := io.CopyN(io.Discard, in, int64(n)); err != nil {
				return
			}
			continue
		}
		buf := make([]byte, n)
		if _, err := io.ReadFull(in, buf); err != nil {
			return
		}
		for i := range buf {
			if buf[i] == '\n' {
				buf[i] = ' '
			}
		}
		conn.SetWriteDeadline(time.Now().Add(5 * time.Second))
		if _, err := conn.Write(append(buf, '\n')); err != nil {
			return
		}
	}
}
