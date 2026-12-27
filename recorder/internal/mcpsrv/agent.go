package mcpsrv

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/AlmogBaku/aos-desktop/recorder/internal/browser"
	"github.com/AlmogBaku/aos-desktop/recorder/internal/callers"
)

type (
	noIn  struct{}
	urlIn struct {
		URL string `json:"url" jsonschema:"http or https address"`
	}
	refIn struct {
		Ref string `json:"ref" jsonschema:"the element's ref from browser_read, for example e12"`
	}
	typeIn struct {
		Ref    string `json:"ref" jsonschema:"the field's ref from browser_read"`
		Text   string `json:"text" jsonschema:"the new content; it replaces what the field holds"`
		Submit bool   `json:"submit,omitempty" jsonschema:"press Enter afterwards"`
	}
	keyIn struct {
		Key string `json:"key" jsonschema:"a key or combination, for example Enter, Escape, Control+a"`
	}
	selectIn struct {
		Ref    string   `json:"ref" jsonschema:"the list's ref from browser_read"`
		Values []string `json:"values" jsonschema:"the options to choose, by value or by label"`
	}
	scrollIn struct {
		Direction string `json:"direction" jsonschema:"up or down"`
	}
	tabsIn struct {
		Do    string `json:"do" jsonschema:"list, switch or close"`
		Index *int   `json:"index,omitempty" jsonschema:"the tab's index, for switch and close"`
	}
	askIn struct {
		Reason string `json:"reason" jsonschema:"one short sentence: what the person must do"`
	}
	viewOut struct {
		Handle string `json:"handle"`
		View   string `json:"view"`
	}
)

// agentBrowser is the calling agent's own browser; no argument can name another one.
func agentBrowser(o Options, req *mcp.CallToolRequest) (*browser.Browser, error) {
	cl, ok := caller(req)
	if !ok || cl.Role != callers.Agent {
		return nil, errDenied
	}
	b := o.Browsers.ByAgent(cl.Name)
	if b == nil {
		return nil, errDenied
	}
	return b, nil
}

func addAgentTools(s *mcp.Server, o Options) {
	addAct(s, o, "open", "Open a web page in your browser. Logins are kept between uses.",
		func(in urlIn) map[string]any { return map[string]any{"url": in.URL} })
	addAct(s, o, "read", "Read the current page as text. Every element you can use has a ref, such as [ref=e12]. Password values are hidden.",
		func(noIn) map[string]any { return map[string]any{} })
	addAct(s, o, "click", "Click an element.",
		func(in refIn) map[string]any { return map[string]any{"ref": in.Ref} })
	addAct(s, o, "type", "Type text into a field.",
		func(in typeIn) map[string]any {
			return map[string]any{"ref": in.Ref, "text": in.Text, "submit": in.Submit}
		})
	addAct(s, o, "key", "Press a key.",
		func(in keyIn) map[string]any { return map[string]any{"key": in.Key} })
	addAct(s, o, "select", "Choose options in a drop-down list.",
		func(in selectIn) map[string]any { return map[string]any{"ref": in.Ref, "values": in.Values} })
	addAct(s, o, "scroll", "Scroll the page by most of a screen.",
		func(in scrollIn) map[string]any { return map[string]any{"direction": in.Direction} })
	addAct(s, o, "tabs", "List, switch or close tabs. A new tab becomes the current one by itself.",
		func(in tabsIn) map[string]any { return map[string]any{"do": in.Do, "index": in.Index} })
	addAct(s, o, "screenshot", "Take a picture of the current page. Use browser_read first; use this when the layout or an image matters.",
		func(noIn) map[string]any { return map[string]any{} })

	addView(s, o, "browser_show", "Show the person your browser live in the chat. Use it when they ask to look.",
		func(*browser.Browser, noIn) (string, error) { return "The live view is open in the chat.", nil })
	addView(s, o, "ask_human", "Ask the person to do something in your browser that you cannot: a CAPTCHA, a login, a code, a payment. It opens the live view in the chat. Then end your turn; they send a message when they are done.",
		func(b *browser.Browser, in askIn) (string, error) {
			reason := strings.TrimSpace(in.Reason)
			if reason == "" || len(reason) > 500 {
				return "", errors.New("reason must be one short sentence")
			}
			b.Ask(reason)
			return "The person was asked. End your turn now. They send a message when they are done.", nil
		})
}

func addAct[In any](s *mcp.Server, o Options, action, desc string, args func(In) map[string]any) {
	mcp.AddTool(s, &mcp.Tool{Name: "browser_" + action, Description: desc},
		func(ctx context.Context, req *mcp.CallToolRequest, in In) (*mcp.CallToolResult, any, error) {
			b, err := agentBrowser(o, req)
			if err != nil {
				return nil, nil, err
			}
			a := args(in)
			a["action"] = action
			out, err := b.Act(ctx, a)
			if err != nil {
				return nil, nil, err
			}
			return actResult(out), nil, nil
		})
}

func actResult(out map[string]any) *mcp.CallToolResult {
	text := fmt.Sprintf("%v\n%v", out["url"], out["title"])
	if tabs, ok := out["tabs"].([]any); ok {
		for _, t := range tabs {
			if m, ok := t.(map[string]any); ok {
				text += fmt.Sprintf("\ntab %v: %v", m["index"], m["url"])
				if m["active"] == true {
					text += " (current)"
				}
			}
		}
	}
	if page, ok := out["text"].(string); ok {
		text += "\n\n" + page
	}
	res := &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: text}}}
	if img, ok := out["image"].(string); ok {
		if raw, err := base64.StdEncoding.DecodeString(img); err == nil {
			res.Content = append(res.Content, &mcp.ImageContent{Data: raw, MIMEType: "image/jpeg"})
		}
	}
	return res
}

func addView[In any](s *mcp.Server, o Options, name, desc string, do func(*browser.Browser, In) (string, error)) {
	mcp.AddTool(s, &mcp.Tool{Name: name, Description: desc,
		Meta: mcp.Meta{"ui": map[string]any{"resourceUri": ConsoleURI, "visibility": []string{"model"}}}},
		func(_ context.Context, req *mcp.CallToolRequest, in In) (*mcp.CallToolResult, viewOut, error) {
			b, err := agentBrowser(o, req)
			if err != nil {
				return nil, viewOut{}, err
			}
			text, err := do(b, in)
			if err != nil {
				return nil, viewOut{}, err
			}
			return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: text}}},
				viewOut{Handle: b.Handle, View: "browser"}, nil
		})
}
