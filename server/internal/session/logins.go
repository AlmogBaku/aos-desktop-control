package session

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"

	"github.com/AlmogBaku/aos-desktop-control/server/internal/machine"
)

// loginStore keeps the saved logins: <dir>/<owner>/<name>.json. Several browsers may use one name
// at once, so a save writes only what changed in its own browser: per cookie and per site, the last
// write wins.
type loginStore struct {
	dir string
	mu  sync.Mutex
}

type storage struct {
	Cookies []map[string]any `json:"cookies"`
	Origins []map[string]any `json:"origins"`
}

func (l *loginStore) path(owner, name string) string {
	return filepath.Join(l.dir, owner, name+".json")
}

// load is the saved state, or an empty one.
func (l *loginStore) load(owner, name string) (machine.State, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.read(owner, name)
}

func (l *loginStore) read(owner, name string) (machine.State, error) {
	var s machine.State
	b, err := os.ReadFile(l.path(owner, name))
	if os.IsNotExist(err) {
		return s, nil
	}
	if err != nil {
		return s, fmt.Errorf("saved logins: %w", err)
	}
	return s, json.Unmarshal(b, &s)
}

// save merges what changed between was and is into the file.
func (l *loginStore) save(owner, name string, was, is machine.State) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	disk, err := l.read(owner, name)
	if err != nil {
		return err
	}
	var a, b, c storage
	for _, x := range []struct {
		raw  json.RawMessage
		into *storage
	}{{was.Storage, &a}, {is.Storage, &b}, {disk.Storage, &c}} {
		if len(x.raw) > 0 {
			if err := json.Unmarshal(x.raw, x.into); err != nil {
				return fmt.Errorf("saved logins: %w", err)
			}
		}
	}
	merged := storage{
		Cookies: merge(a.Cookies, b.Cookies, c.Cookies, "name", "domain", "path"),
		Origins: merge(a.Origins, b.Origins, c.Origins, "origin"),
	}
	raw, err := json.Marshal(merged)
	if err != nil {
		return err
	}
	out, err := json.Marshal(machine.State{Identity: is.Identity, Storage: raw})
	if err != nil {
		return err
	}
	return writeFile(l.path(owner, name), out)
}

func merge(was, is, disk []map[string]any, key ...string) []map[string]any {
	id := func(m map[string]any) string {
		var s strings.Builder
		for _, k := range key {
			s.WriteString(fmt.Sprint(m[k]) + "\x00")
		}
		return s.String()
	}
	index := func(list []map[string]any) map[string]map[string]any {
		out := map[string]map[string]any{}
		for _, m := range list {
			out[id(m)] = m
		}
		return out
	}
	before, now := index(was), index(is)
	out := []map[string]any{}
	done := map[string]bool{}
	for _, m := range disk {
		k := id(m)
		done[k] = true
		if reflect.DeepEqual(before[k], now[k]) { // this browser did not touch it
			out = append(out, m)
		} else if now[k] != nil {
			out = append(out, now[k])
		}
	}
	for _, m := range is {
		if k := id(m); !done[k] && !reflect.DeepEqual(before[k], m) {
			out = append(out, m)
		}
	}
	return out
}

// writeFile replaces a private file in one step.
func writeFile(path string, b []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}
