package session

import (
	"context"
	"io"
	"os"
	"path/filepath"

	"github.com/AlmogBaku/aos-desktop-control/server/internal/machine"
)

// moving holds the files of a browser between two containers.
func (m *Manager) moving(name string) string { return filepath.Join(m.Dir, "moving", name) }

// takeFiles copies the folder of a container that is about to stop.
func (s *Session) takeFiles(ctx context.Context, m *machine.Machine) error {
	files, err := m.Files(ctx)
	if err != nil || len(files) == 0 {
		return err
	}
	dir := s.mgr.moving(s.saved.Name)
	if err := os.RemoveAll(dir); err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	for _, f := range files {
		if err := takeFile(ctx, m, f.Name, filepath.Join(dir, f.Name)); err != nil {
			_ = os.RemoveAll(dir)
			return err
		}
	}
	return nil
}

func takeFile(ctx context.Context, m *machine.Machine, name, to string) error {
	in, _, err := m.GetFile(ctx, name)
	if err != nil {
		return err
	}
	defer func() { _ = in.Close() }()
	out, err := os.OpenFile(to, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		return err
	}
	return out.Close()
}

// giveFiles puts them in the container that took its place.
func (s *Session) giveFiles(ctx context.Context, m *machine.Machine) {
	dir := s.mgr.moving(s.saved.Name)
	files, err := os.ReadDir(dir)
	if err != nil { // there were none
		return
	}
	for _, f := range files {
		if err := giveFile(ctx, m, f.Name(), filepath.Join(dir, f.Name())); err != nil {
			s.log.Warnw("a file was lost on the way to the new browser", "error", err)
		}
	}
	_ = os.RemoveAll(dir)
}

func giveFile(ctx context.Context, m *machine.Machine, name, from string) error {
	in, err := os.Open(from)
	if err != nil {
		return err
	}
	defer func() { _ = in.Close() }()
	return m.PutFile(ctx, name, in, -1)
}
