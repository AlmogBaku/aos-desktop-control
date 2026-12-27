package recording

import (
	"bytes"
	"fmt"
	"image"
	"image/png"
	"sync"
	"time"
)

// FrameSource is the single owner of an RFB client used to grab framebuffer
// keyframes. Both recording keyframes AND the on-demand /screenshot endpoint go
// through this one client, serialized by a mutex (Issue 9A). There is no second
// client and no shared image cache — every grab is an independent, serialized,
// on-demand capture. This is what makes concurrent keyframe + /screenshot safe:
// they can't interleave FramebufferUpdateRequests on the wire.
//
// The client is created lazily and reconnected on error, so the workspace can
// come up after vnc-mgmt without a startup ordering constraint.
type FrameSource struct {
	addr string

	mu     sync.Mutex
	client *vncClient
}

// NewFrameSource returns a frame source for the workspace RFB at addr.
func NewFrameSource(addr string) *FrameSource {
	return &FrameSource{addr: addr}
}

// ensureClient returns a connected client, dialing/redialing as needed. Caller
// must hold fs.mu.
func (fs *FrameSource) ensureClient() (*vncClient, error) {
	if fs.client != nil {
		return fs.client, nil
	}
	c, err := dialVNC(fs.addr, 5*time.Second)
	if err != nil {
		return nil, err
	}
	fs.client = c
	return c, nil
}

// dropClient closes and clears the client so the next grab reconnects. Caller
// must hold fs.mu.
func (fs *FrameSource) dropClient() {
	if fs.client != nil {
		_ = fs.client.Close()
		fs.client = nil
	}
}

// Capture grabs the full framebuffer as an RGBA image. Serialized: only one
// capture runs at a time across all callers.
func (fs *FrameSource) Capture() (*image.RGBA, error) {
	fs.mu.Lock()
	defer fs.mu.Unlock()

	c, err := fs.ensureClient()
	if err != nil {
		return nil, err
	}
	img, err := c.Capture(time.Now().Add(10 * time.Second))
	if err != nil {
		// A failed capture may have left the stream mid-message; reconnect next time.
		fs.dropClient()
		return nil, fmt.Errorf("capture: %w", err)
	}
	return img, nil
}

// CapturePNG grabs the full framebuffer and encodes it as lossless PNG bytes.
func (fs *FrameSource) CapturePNG() ([]byte, error) {
	img, err := fs.Capture()
	if err != nil {
		return nil, err
	}
	return encodePNG(img)
}

// CaptureRegionPNG grabs the full framebuffer, crops to [x1,y1,x2,y2] (clamped
// to the image bounds), and encodes lossless PNG. This mirrors Claude's `zoom`
// action: a 1:1-pixel crop is the real OCR lever (resolution is capped at the
// workspace geometry anyway).
func (fs *FrameSource) CaptureRegionPNG(x1, y1, x2, y2 int) ([]byte, error) {
	img, err := fs.Capture()
	if err != nil {
		return nil, err
	}
	r := image.Rect(x1, y1, x2, y2).Intersect(img.Bounds())
	if r.Empty() {
		return nil, fmt.Errorf("region %v is outside framebuffer %v", image.Rect(x1, y1, x2, y2), img.Bounds())
	}
	return encodePNG(img.SubImage(r))
}

// Close releases the underlying client.
func (fs *FrameSource) Close() {
	fs.mu.Lock()
	defer fs.mu.Unlock()
	fs.dropClient()
}

func encodePNG(img image.Image) ([]byte, error) {
	var buf bytes.Buffer
	enc := png.Encoder{CompressionLevel: png.DefaultCompression}
	if err := enc.Encode(&buf, img); err != nil {
		return nil, fmt.Errorf("png encode: %w", err)
	}
	return buf.Bytes(), nil
}
