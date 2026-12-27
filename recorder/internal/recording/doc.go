// Package recording is the single source of session recording: it consumes RFB framer events via
// the proxy tap, drives text reconstruction, grabs keyframes from the workspace, takes the
// workspace's dom/net/nav records, writes events.jsonl / meta.json / frames, and on stop exports
// steps.jsonl + timeline.md. Narration is in the chat (M5), not here.
package recording
