// Command devmcp is a small MCP client for checking a running server by hand and from tools/*.sh.
// Keys are read from files, never from the command line.
//
//	devmcp token -out FILE -name NAME       write a key (0600), print NAME:<sha256>
//	devmcp list  -url URL -token-file FILE  the tools, as JSON
//	devmcp call  -url URL -token-file FILE [-picture FILE] TOOL '{"k":"v"}'  exit 3 on a tool error
//	devmcp read  -url URL -token-file FILE  the view's page: size and _meta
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
		log.Fatal("usage: devmcp token|list|call|read …")
	}
	cmd := os.Args[1]
	fs := flag.NewFlagSet(cmd, flag.ExitOnError)
	url := fs.String("url", "http://127.0.0.1:18091/mcp", "the MCP address")
	tokenFile := fs.String("token-file", "", "caller token file")
	out := fs.String("out", "", "token: write the new token here (0600)")
	name := fs.String("name", "", "token: caller name for the hash line")
	picture := fs.String("picture", "", "call: write the picture in the answer here")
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
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	hc := &http.Client{Transport: bearer{strings.TrimSpace(string(tok)), http.DefaultTransport}}
	client := mcp.NewClient(&mcp.Implementation{Name: "devmcp", Version: "dev"}, nil)
	cs, err := client.Connect(ctx, &mcp.StreamableClientTransport{Endpoint: *url, HTTPClient: hc, DisableStandaloneSSE: true}, nil)
	if err != nil {
		log.Fatalf("connect: %v", err)
	}
	defer func() { _ = cs.Close() }()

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
		res, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: fs.Arg(0), Arguments: args})
		if err != nil {
			log.Fatal(err)
		}
		show(res, *picture)
		if res.IsError {
			os.Exit(3)
		}
	case "read":
		res, err := cs.ReadResource(ctx, &mcp.ReadResourceParams{URI: "ui://desktop/console"})
		if err != nil {
			log.Fatal(err)
		}
		for _, c := range res.Contents {
			b, _ := json.Marshal(c.Meta)
			fmt.Printf("%s %s %d %s\n", c.URI, c.MIMEType, len(c.Text), b)
		}
	default:
		log.Fatalf("unknown command %q", cmd)
	}
}

// show prints the text, then the structured answer on one line. A picture goes to a file.
func show(res *mcp.CallToolResult, picture string) {
	for _, c := range res.Content {
		switch c := c.(type) {
		case *mcp.TextContent:
			fmt.Println(c.Text)
		case *mcp.ImageContent:
			fmt.Printf("[picture, %s, %d bytes]\n", c.MIMEType, len(c.Data))
			if picture != "" {
				if err := os.WriteFile(picture, c.Data, 0o600); err != nil {
					log.Fatal(err)
				}
			}
		}
	}
	if res.StructuredContent != nil {
		b, _ := json.Marshal(res.StructuredContent)
		fmt.Println(string(b))
	}
}
