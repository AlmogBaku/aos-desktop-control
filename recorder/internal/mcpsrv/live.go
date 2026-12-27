package mcpsrv

import (
	"context"
	"encoding/base64"
	"errors"

	"github.com/gorilla/websocket"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/AlmogBaku/aos-desktop/recorder/internal/browser"
	"github.com/AlmogBaku/aos-desktop/recorder/internal/live"
	"github.com/AlmogBaku/aos-desktop/recorder/internal/proxy"
)

type liveIn struct {
	Handle string   `json:"handle" jsonschema:"the handle the opening tool returned"`
	Conn   string   `json:"conn,omitempty" jsonschema:"the stream; leave out to open one"`
	Viewer string   `json:"viewer,omitempty" jsonschema:"on open, browser view: the viewer id of an earlier stream, to keep control over a reconnect"`
	Got    uint64   `json:"got,omitempty" jsonschema:"poll: the seq of the last answer received"`
	N      uint64   `json:"n,omitempty" jsonschema:"input: the batch's number, from 1"`
	Send   []string `json:"send,omitempty" jsonschema:"input: messages, t + text or b + base64"`
	Close  bool     `json:"close,omitempty" jsonschema:"end the stream"`
}

type liveOut struct {
	Conn     string   `json:"conn,omitempty"`
	Viewer   string   `json:"viewer,omitempty"`
	Seq      uint64   `json:"seq,omitempty"`
	Messages []string `json:"messages,omitempty"`
	Closed   int      `json:"closed,omitempty"`
}

// addLive adds the one tool that carries both live views (internal/live). A call opens a stream,
// sends input, or waits for what to show next.
func addLive(s *mcp.Server, o Options) {
	streams := o.Streams
	mcp.AddTool(s, appOnly("live", "Carries the live picture and the person's input."),
		func(ctx context.Context, req *mcp.CallToolRequest, in liveIn) (*mcp.CallToolResult, liveOut, error) {
			// Without this the SDK repeats the whole answer as text.
			res := &mcp.CallToolResult{Content: []mcp.Content{}}
			b := resolveBrowser(o, req, in.Handle)
			if b == nil {
				if _, err := resolve(o, req, in.Handle); err != nil {
					return nil, liveOut{}, err
				}
			}
			if in.Conn == "" {
				if b != nil {
					viewer := in.Viewer
					if !handleRe.MatchString(viewer) {
						viewer = browser.NewID()
					}
					c := streams.Open(in.Handle, true)
					go b.Relay(context.Background(), c, viewer)
					return res, liveOut{Conn: c.ID, Viewer: viewer}, nil
				}
				c, err := openDesktopStream(o, req, in.Handle)
				if err != nil {
					return nil, liveOut{}, err
				}
				return res, liveOut{Conn: c.ID}, nil
			}
			c := streams.Get(in.Handle, in.Conn)
			switch {
			case c == nil: // it ended: the view opens a new one
				return res, liveOut{Closed: websocket.CloseAbnormalClosure}, nil
			case in.Close:
				_ = c.Close()
				return res, liveOut{}, nil
			case in.N > 0:
				msgs, err := decode(in.Send)
				if err == nil {
					err = c.Send(in.N, msgs)
				}
				if errors.Is(err, live.ErrClosed) {
					err = nil // the poll says so
				}
				return res, liveOut{}, err
			}
			seq, msgs, code := c.Poll(ctx, in.Got, live.Hold)
			return res, liveOut{Seq: seq, Messages: encode(msgs), Closed: code}, nil
		})
}

// openDesktopStream shows a guest desktop in one view at a time: a newer one replaces the old.
func openDesktopStream(o Options, req *mcp.CallToolRequest, handle string) (*live.Conn, error) {
	d, err := resolve(o, req, handle)
	if err != nil {
		return nil, err
	}
	lease := d.Lease()
	if lease == nil {
		return nil, errHandle
	}
	c := o.Streams.Open(handle, false)
	gen, err := d.SetWSCloser(func() { c.CloseWith(live.CodeReplaced) })
	if err != nil || d.Lease() == nil { // closed meanwhile: never relay to a released workspace
		_ = c.Close()
		return nil, errHandle
	}
	d.Touch()
	go func() {
		if err := proxy.Relay(context.Background(), c, lease.RFBSock(), d.Recording(), o.Log); err != nil {
			_ = c.Close()
		}
		d.WSDone(gen)
	}()
	return c, nil
}

func encode(msgs []live.Message) []string {
	out := make([]string, 0, len(msgs))
	for _, m := range msgs {
		if m.Kind == websocket.TextMessage {
			out = append(out, "t"+string(m.Data))
		} else {
			out = append(out, "b"+base64.StdEncoding.EncodeToString(m.Data))
		}
	}
	return out
}

func decode(in []string) ([]live.Message, error) {
	out := make([]live.Message, 0, len(in))
	for _, s := range in {
		if s == "" {
			return nil, errors.New("empty message")
		}
		m := live.Message{Kind: websocket.TextMessage, Data: []byte(s[1:])}
		if s[0] == 'b' {
			raw, err := base64.StdEncoding.DecodeString(s[1:])
			if err != nil {
				return nil, errors.New("message is not base64")
			}
			m = live.Message{Kind: websocket.BinaryMessage, Data: raw}
		}
		out = append(out, m)
	}
	return out, nil
}
