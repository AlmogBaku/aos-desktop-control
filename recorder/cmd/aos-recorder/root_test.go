package main

import (
	"bytes"
	"context"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"

	"go.uber.org/zap"
)

// TestRootHelpListsVersionAndCompletion asserts the CLI is self-documenting.
func TestRootHelpListsVersionAndCompletion(t *testing.T) {
	cmd := newRootCmd()
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(&out)
	cmd.SetArgs([]string{"--help"})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("--help: %v", err)
	}
	help := out.String()
	for _, want := range []string{"aos-recorder", "AOS_DESKTOP_PORT"} {
		if !strings.Contains(help, want) {
			t.Errorf("help missing %q", want)
		}
	}
}

// TestVersionCommand checks the version subcommand prints to stdout.
func TestVersionCommand(t *testing.T) {
	cmd := newRootCmd()
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetArgs([]string{"version"})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("version: %v", err)
	}
	if !strings.Contains(out.String(), "aos-recorder") {
		t.Errorf("version output = %q, want it to mention aos-recorder", out.String())
	}
}

// TestCompletionCommand checks a completion script is emitted.
func TestCompletionCommand(t *testing.T) {
	cmd := newRootCmd()
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetArgs([]string{"completion", "bash"})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("completion bash: %v", err)
	}
	if out.Len() == 0 {
		t.Error("expected a completion script on stdout")
	}

	bad := newRootCmd()
	bad.SetOut(new(bytes.Buffer))
	bad.SetErr(new(bytes.Buffer))
	bad.SetArgs([]string{"completion", "tcsh"})
	if err := bad.Execute(); err == nil {
		t.Error("expected an error for an unsupported shell")
	}
}

// TestUnknownFlagRejected ensures bad invocations fail.
func TestUnknownFlagRejected(t *testing.T) {
	cmd := newRootCmd()
	cmd.SetOut(new(bytes.Buffer))
	cmd.SetErr(new(bytes.Buffer))
	cmd.SetArgs([]string{"--not-a-flag"})
	if err := cmd.Execute(); err == nil {
		t.Error("expected error for unknown flag")
	}
}

// TestRunServersStopsOnContextCancel proves graceful shutdown.
func TestRunServersStopsOnContextCancel(t *testing.T) {
	srv := &http.Server{Addr: "127.0.0.1:0", ReadHeaderTimeout: time.Second}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	log := zap.NewNop().Sugar()

	done := make(chan error, 1)
	go func() {
		done <- runServersWithListeners(ctx, log, []serverWithListener{
			{srv: srv, ln: ln},
		})
	}()

	time.Sleep(50 * time.Millisecond)
	addr := ln.Addr().String()
	cancel()

	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("runServers returned error on clean shutdown: %v", err)
		}
	case <-time.After(shutdownTimeout + 2*time.Second):
		t.Fatal("runServers did not return within the shutdown window after cancel")
	}

	conn, derr := net.DialTimeout("tcp", addr, 200*time.Millisecond)
	if derr == nil {
		_ = conn.Close()
		t.Fatal("listener still accepting connections after shutdown")
	}
}
