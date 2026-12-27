package recording

import (
	"image"
	"sync"
	"testing"
	"time"

	"github.com/AlmogBaku/aos-desktop/recorder/internal/rfbtest"
)

// --- tests for the screenshot client + frame source ------------------------

func TestVNCClientCaptureSolidColor(t *testing.T) {
	srv := rfbtest.New(t, 64, 48, [3]byte{10, 20, 30})
	defer srv.Close()

	c, err := dialVNC(srv.Addr(), 2*time.Second)
	if err != nil {
		t.Fatalf("dialVNC: %v", err)
	}
	defer c.Close()
	if c.width != 64 || c.height != 48 {
		t.Fatalf("geometry = %dx%d, want 64x48", c.width, c.height)
	}
	img, err := c.Capture(time.Now().Add(2 * time.Second))
	if err != nil {
		t.Fatalf("Capture: %v", err)
	}
	assertSolid(t, img, 10, 20, 30)
}

func TestFrameSourceCaptureAndRegion(t *testing.T) {
	srv := rfbtest.New(t, 100, 80, [3]byte{200, 100, 50})
	defer srv.Close()
	fs := NewFrameSource(srv.Addr())
	defer fs.Close()

	full, err := fs.CapturePNG()
	if err != nil {
		t.Fatalf("CapturePNG: %v", err)
	}
	if len(full) == 0 {
		t.Fatal("empty PNG")
	}
	// Region crop within bounds.
	crop, err := fs.CaptureRegionPNG(10, 10, 30, 30)
	if err != nil {
		t.Fatalf("CaptureRegionPNG: %v", err)
	}
	if len(crop) == 0 {
		t.Fatal("empty region PNG")
	}
	// Out-of-bounds region → error.
	if _, err := fs.CaptureRegionPNG(1000, 1000, 1100, 1100); err == nil {
		t.Fatal("expected error for region outside framebuffer")
	}
}

// TestFrameSourceConcurrentGrabs is the G1 -race test: a keyframe grab and a
// /screenshot issued concurrently must both return valid frames, serialized,
// with no corruption or deadlock — proving the single-client mutex (Issue 9A).
func TestFrameSourceConcurrentGrabs(t *testing.T) {
	srv := rfbtest.New(t, 80, 60, [3]byte{1, 2, 3})
	defer srv.Close()
	fs := NewFrameSource(srv.Addr())
	defer fs.Close()

	const n = 20
	var wg sync.WaitGroup
	errs := make(chan error, n*2)
	for range n {
		wg.Add(2)
		go func() {
			defer wg.Done()
			img, err := fs.Capture()
			if err != nil {
				errs <- err
				return
			}
			if img.Bounds().Dx() != 80 || img.Bounds().Dy() != 60 {
				errs <- errSize
			}
		}()
		go func() {
			defer wg.Done()
			if _, err := fs.CapturePNG(); err != nil {
				errs <- err
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("concurrent grab failed: %v", err)
	}
	// Exactly one underlying RFB connection should have been used (reused, not
	// reconnected per grab).
	if c := srv.ConnCount(); c != 1 {
		t.Fatalf("connCount = %d, want 1 (single reused client)", c)
	}
}

var errSize = &sizeErr{}

type sizeErr struct{}

func (*sizeErr) Error() string { return "unexpected frame size" }

func assertSolid(t *testing.T, img *image.RGBA, r, g, b uint8) {
	t.Helper()
	bounds := img.Bounds()
	for _, pt := range [][2]int{{0, 0}, {bounds.Dx() - 1, bounds.Dy() - 1}, {bounds.Dx() / 2, bounds.Dy() / 2}} {
		c := img.RGBAAt(pt[0], pt[1])
		if c.R != r || c.G != g || c.B != b || c.A != 0xff {
			t.Fatalf("pixel (%d,%d) = %v, want (%d,%d,%d,255)", pt[0], pt[1], c, r, g, b)
		}
	}
}
