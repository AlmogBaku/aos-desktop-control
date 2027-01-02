package mcpsrv

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"regexp"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/AlmogBaku/aos-desktop-control/server/internal/callers"
	"github.com/AlmogBaku/aos-desktop-control/server/internal/machine"
	"github.com/AlmogBaku/aos-desktop-control/server/internal/session"
)

const (
	pageURI  = "ui://desktop/console"
	pageMIME = "text/html;profile=mcp-app"
)

var refRe = regexp.MustCompile(`^s-[a-z2-7]{8}$`)

var errHandle = errors.New("unknown handle")

type (
	guestIn struct {
		Ref string `json:"ref" jsonschema:"the subject's ref, s- followed by 8 base32 characters"`
	}
	handleOut struct {
		Handle string `json:"handle"`
		Shown  int    `json:"shown"`
	}
	handleIn struct {
		Handle string `json:"handle" jsonschema:"the handle the opening tool returned"`
	}
	controlIn struct {
		Handle string `json:"handle" jsonschema:"the handle the opening tool returned"`
		Do     string `json:"do" jsonschema:"take, hand_back, or back for the page before"`
	}
	speechIn struct {
		Handle string `json:"handle" jsonschema:"the handle the opening tool returned"`
		At     int64  `json:"at" jsonschema:"when the piece began, in milliseconds from the start of the recording"`
		MIME   string `json:"mime" jsonschema:"audio/webm, audio/mp4 or audio/ogg"`
		Audio  string `json:"audio" jsonschema:"base64"`
	}
	addressOut struct {
		URL    string    `json:"url"`
		Status statusOut `json:"status"`
	}
	statusOut struct {
		State     string `json:"state"`            // closed, starting, headless or screen
		Screen    string `json:"screen,omitempty"` // changes when another screen takes its place
		Shown     int    `json:"shown"`            // only the message that opened it last shows it by itself
		View      string `json:"view,omitempty"`   // the newest live view; Selkies ends the others
		Guest     bool   `json:"guest"`
		Human     bool   `json:"human"`
		Reason    string `json:"reason,omitempty"`
		Page      string `json:"page,omitempty"`
		Teach     bool   `json:"teach"` // the person wants to show the agent something: offer to record
		Recording string `json:"recording,omitempty"`
		T         int64  `json:"t"`
		Voice     string `json:"voice,omitempty"` // who turns speech into text; empty: nobody does
		KeepDays  int    `json:"keep_days"`       // how long pictures and audio stay
	}
	recordingOut struct {
		Session string `json:"session"`
	}
)

func opensView(visibility string) mcp.Meta {
	return mcp.Meta{"ui": map[string]any{"resourceUri": pageURI, "visibility": []string{visibility}}}
}

func addPage(s *mcp.Server, o Options) {
	s.AddResource(&mcp.Resource{URI: pageURI, Name: "desktop-console", Title: "Desktop", MIMEType: pageMIME},
		func(_ context.Context, req *mcp.ReadResourceRequest) (*mcp.ReadResourceResult, error) {
			if req.Params.URI != pageURI {
				return nil, mcp.ResourceNotFoundError(req.Params.URI)
			}
			allow := map[string]any{"microphone": map[string]any{}, "camera": map[string]any{}, "clipboardWrite": map[string]any{}}
			return &mcp.ReadResourceResult{Contents: []*mcp.ResourceContents{{
				URI: pageURI, MIMEType: pageMIME, Text: o.Console,
				Meta: mcp.Meta{"ui": map[string]any{
					"csp":         map[string]any{"frameDomains": []string{o.Views.PublicURL}},
					"permissions": allow,
				}},
			}}}, nil
		})
}

func addGuestTool(s *mcp.Server, o Options) {
	mcp.AddTool(s, &mcp.Tool{
		Name: "open_desktop", Meta: opensView("model"),
		Description: "Open a hosted desktop for the subject with this ref; the subject sees it in the chat and can record their work.",
	},
		func(ctx context.Context, req *mcp.CallToolRequest, in guestIn) (*mcp.CallToolResult, handleOut, error) {
			owner, err := caller(req, callers.Interviewer)
			if err != nil {
				return nil, handleOut{}, err
			}
			if !refRe.MatchString(in.Ref) {
				return nil, handleOut{}, errors.New("ref must match s-[a-z2-7]{8}")
			}
			g := o.Sessions.Guest(owner, in.Ref)
			if _, err := g.Open(ctx, machine.Screen); err != nil {
				return nil, handleOut{}, err
			}
			return text("desktop opened for " + in.Ref), handleOut{Handle: g.Handle(), Shown: g.Show()}, nil
		})
}

// personTool adds a tool that only a person's view calls: in a chat with the handle it was opened with,
// and behind a link for the link's session.
func personTool[In, Out any](s *mcp.Server, o Options, name, desc string, handle func(In) string, do func(context.Context, *session.Session, In) (Out, error)) {
	o.Views.Calls[name] = func(ctx context.Context, sess *session.Session, args json.RawMessage) (any, error) {
		var in In
		if err := json.Unmarshal(args, &in); err != nil {
			return nil, errors.New("the arguments are not valid")
		}
		return do(ctx, sess, in)
	}
	mcp.AddTool(s, &mcp.Tool{Name: name, Description: desc, Meta: opensView("app")},
		func(ctx context.Context, req *mcp.CallToolRequest, in In) (*mcp.CallToolResult, Out, error) {
			var none Out
			if _, err := caller(req, callers.Host); err != nil {
				return nil, none, errHandle
			}
			sess := o.Sessions.ByHandle(handle(in))
			if sess == nil {
				return nil, none, errHandle
			}
			out, err := do(ctx, sess, in)
			// Without empty content the SDK repeats the whole answer as text.
			return &mcp.CallToolResult{Content: []mcp.Content{}}, out, err
		})
}

func addPersonTools(s *mcp.Server, o Options) {
	byHandle := func(in handleIn) string { return in.Handle }

	personTool(s, o, "view_open", "The address of the live view.", byHandle,
		func(ctx context.Context, sess *session.Session, _ handleIn) (addressOut, error) {
			if err := sess.Watch(ctx); err != nil {
				return addressOut{}, err
			}
			return addressOut{URL: o.Views.Open(sess), Status: status(o, sess)}, nil
		})
	personTool(s, o, "status", "What the desktop is doing.", byHandle,
		func(_ context.Context, sess *session.Session, _ handleIn) (statusOut, error) {
			return status(o, sess), nil
		})
	personTool(s, o, "control", "Take control of the desktop, go back a page in it, or hand it back to the agent.",
		func(in controlIn) string { return in.Handle },
		func(ctx context.Context, sess *session.Session, in controlIn) (statusOut, error) {
			err := errors.New("do must be take, hand_back or back")
			switch in.Do {
			case "take":
				err = sess.Take(ctx)
			case "hand_back":
				err = sess.HandBack(ctx)
			case "back":
				err = sess.Back(ctx)
			}
			return status(o, sess), err
		})
	personTool(s, o, "record_start", "Start recording what the person does.", byHandle,
		func(_ context.Context, sess *session.Session, _ handleIn) (recordingOut, error) {
			if free, err := o.FreeBytes(); err != nil || free < minFree {
				return recordingOut{}, errors.New("not enough disk space to record")
			}
			rec, err := sess.Record()
			if errors.Is(err, session.ErrClosed) {
				return recordingOut{}, err
			}
			if err != nil {
				o.Log.Warnw("a recording did not start", "error", err)
				return recordingOut{}, errors.New("the recording did not start")
			}
			return recordingOut{Session: rec.ID}, nil
		})
	personTool(s, o, "record_stop", "Stop recording.", byHandle,
		func(_ context.Context, sess *session.Session, _ handleIn) (recordingOut, error) {
			rec := sess.StopRecording()
			if rec == nil {
				return recordingOut{}, errors.New("nothing is being recorded")
			}
			return recordingOut{Session: rec.ID}, nil
		})
	personTool(s, o, "speech", "One piece of what the person says while recording.",
		func(in speechIn) string { return in.Handle },
		func(_ context.Context, sess *session.Session, in speechIn) (struct{}, error) {
			rec := sess.Status().Recorder
			if rec == nil {
				return struct{}{}, errors.New("nothing is being recorded")
			}
			audio, err := base64.StdEncoding.DecodeString(in.Audio)
			if err != nil || len(audio) == 0 || in.At < 0 {
				return struct{}{}, errors.New("audio must be base64, and at 0 or more")
			}
			return struct{}{}, rec.Speech(time.Duration(in.At)*time.Millisecond, in.MIME, audio)
		})
}

func status(o Options, sess *session.Session) statusOut {
	st := sess.Status()
	out := statusOut{
		State: string(st.Mode), Shown: st.Shown, View: o.Views.Newest(sess), Guest: st.Guest, Human: st.Human, Reason: st.Reason, Teach: st.Teach, Page: st.URL,
		Voice: o.Voice, KeepDays: o.KeepDays,
	}
	if m := sess.Screen(); m != nil {
		out.Screen = m.ID[:min(12, len(m.ID))]
	}
	switch {
	case st.Starting:
		out.State = "starting"
	case st.Mode == "":
		out.State = "closed"
	}
	if st.Recorder != nil {
		out.Recording, out.T = st.Recorder.ID, time.Since(st.Recorder.Started).Milliseconds()
	}
	return out
}
