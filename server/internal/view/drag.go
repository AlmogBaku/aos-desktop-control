package view

import (
	"strings"
	"time"
)

// The browser takes about one position of the mouse for each picture it draws. A slow connection
// delivers a line drawn with the mouse in clumps, of which only the last point would be left: a
// signature with ten corners. So points that came together are spread out again.
const (
	pictureTime = 16 * time.Millisecond
	// catchUp is about how long a clump may take, so that the line does not fall behind the hand.
	catchUp = 100 * time.Millisecond
	// clump is how many messages wait at most; then the connection itself waits.
	clump = 256
)

// drags says whether msg moves the mouse with a button held: m,<x>,<y>,<buttons>,…
func drags(msg string) bool {
	f := strings.SplitN(msg, ",", 5)
	return len(f) > 3 && f[0] == "m" && f[3] != "0"
}

// spread sends what the person did, in its order, until in closes or a message cannot be sent.
func spread(in <-chan string, send func(string) error) error {
	for msg := range in {
		if err := send(msg); err != nil {
			return err
		}
		if n := len(in); n > 0 && drags(msg) {
			time.Sleep(min(pictureTime, catchUp/time.Duration(n)))
		}
	}
	return nil
}
