// devmcp — DEVELOPMENT ONLY. A minimal MCP client for the recorder's round trip: mints a caller
// token (printing only its hash line), calls tools, reads the console resource, and drives the
// fixture over RFB with a ticket from ws_ticket. Tokens are read from files, never argv.
//
//	devmcp token -out FILE -name NAME          write a token (0600), print NAME:<sha256>
//	devmcp list  -url URL -token-file FILE      tools/list as JSON
//	devmcp call  -url URL -token-file FILE TOOL '{"k":"v"}'   print structuredContent; exit 3 on a tool error
//	devmcp read  -url URL -token-file FILE      resources/read ui://desktop/console, print size + _meta
//	devmcp drive -url URL -token-file FILE -handle H [-keys …] [-hold D]
package main

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type bearer struct {
	tok  string
	base http.RoundTripper
}

func (b bearer) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Set("Authorization", "Bearer "+b.tok)
	return b.base.RoundTrip(r)
}

func main() {
	if len(os.Args) < 2 {
		log.Fatal("usage: devmcp token|list|call|read|drive …")
	}
	cmd := os.Args[1]
	fs := flag.NewFlagSet(cmd, flag.ExitOnError)
	url := fs.String("url", "http://127.0.0.1:18091/mcp", "recorder MCP endpoint")
	tokenFile := fs.String("token-file", "", "caller token file")
	out := fs.String("out", "", "token: write the new token here (0600)")
	name := fs.String("name", "", "token: caller name for the hash line")
	handle := fs.String("handle", "", "drive: handle from open_desktop")
	keys := fs.String("keys", "Tab,Ada,Tab,Tab,Return", "drive: comma-separated keys (Tab/Return/Escape or literal text)")
	hold := fs.Duration("hold", 0, "drive: only connect and hold this long, no input")
	_ = fs.Parse(os.Args[2:])

	if cmd == "token" {
		raw := make([]byte, 32)
		if _, err := rand.Read(raw); err != nil {
			log.Fatal(err)
		}
		tok := base64.RawURLEncoding.EncodeToString(raw)
		if *out == "" || *name == "" {
			log.Fatal("token needs -out and -name")
		}
		if err := os.WriteFile(*out, []byte(tok), 0o600); err != nil {
			log.Fatal(err)
		}
		sum := sha256.Sum256([]byte(tok))
		fmt.Printf("%s:%s\n", *name, hex.EncodeToString(sum[:]))
		return
	}

	tok, err := os.ReadFile(*tokenFile)
	if err != nil {
		log.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second+*hold)
	defer cancel()
	hc := &http.Client{Transport: bearer{strings.TrimSpace(string(tok)), http.DefaultTransport}}
	client := mcp.NewClient(&mcp.Implementation{Name: "devmcp", Version: "dev"}, nil)
	cs, err := client.Connect(ctx, &mcp.StreamableClientTransport{Endpoint: *url, HTTPClient: hc, DisableStandaloneSSE: true}, nil)
	if err != nil {
		log.Fatalf("connect: %v", err)
	}
	defer cs.Close()

	call := func(tool string, args map[string]any) json.RawMessage {
		res, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: tool, Arguments: args})
		if err != nil {
			log.Fatalf("%s: %v", tool, err)
		}
		if res.IsError {
			msg := ""
			for _, c := range res.Content {
				if t, ok := c.(*mcp.TextContent); ok {
					msg += t.Text
				}
			}
			fmt.Fprintf(os.Stderr, "%s: tool error: %s\n", tool, msg)
			os.Exit(3)
		}
		if res.StructuredContent == nil && len(res.Content) > 0 { // the browser tools answer in text
			if t, ok := res.Content[0].(*mcp.TextContent); ok {
				return json.RawMessage(t.Text)
			}
		}
		b, _ := json.Marshal(res.StructuredContent)
		return b
	}

	switch cmd {
	case "list":
		res, err := cs.ListTools(ctx, nil)
		if err != nil {
			log.Fatal(err)
		}
		b, _ := json.Marshal(res.Tools)
		fmt.Println(string(b))
	case "call":
		if fs.NArg() < 1 {
			log.Fatal("call TOOL [json-args]")
		}
		args := map[string]any{}
		if fs.NArg() > 1 {
			if err := json.Unmarshal([]byte(fs.Arg(1)), &args); err != nil {
				log.Fatal(err)
			}
		}
		fmt.Println(string(call(fs.Arg(0), args)))
	case "read":
		res, err := cs.ReadResource(ctx, &mcp.ReadResourceParams{URI: "ui://desktop/console"})
		if err != nil {
			log.Fatal(err)
		}
		for _, c := range res.Contents {
			b, _ := json.Marshal(c.Meta)
			fmt.Printf("%s %s %d %s\n", c.URI, c.MIMEType, len(c.Text), b)
		}
	case "drive":
		var t struct{ URL, Ticket string }
		if err := json.Unmarshal(call("ws_ticket", map[string]any{"handle": *handle}), &t); err != nil || t.Ticket == "" {
			log.Fatalf("ticket parse: %v", err)
		}
		ks := strings.Split(*keys, ",")
		if *hold > 0 {
			ks = nil
		}
		if err := drive(t.URL+"?ticket="+t.Ticket, ks, *hold); err != nil {
			log.Fatal(err)
		}
	default:
		log.Fatalf("unknown command %q", cmd)
	}
}
