package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const indexFixture = `<head>
<meta name="aos-retention-days" content="__AOS_RETENTION_DAYS__">
</head>`

func TestRenderIndexInjectsFlags(t *testing.T) {
	out := string(renderIndex([]byte(indexFixture), consoleFlags{RetentionDays: 7}))
	if !strings.Contains(out, `content="7"`) {
		t.Errorf("missing retention in\n%s", out)
	}
	if strings.Contains(out, "__AOS_") {
		t.Errorf("placeholder left: %s", out)
	}
}

func TestConsoleLoaderReadsIndex(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "index.html"), []byte(indexFixture), 0o644); err != nil {
		t.Fatal(err)
	}
	out, err := consoleLoader(dir, consoleFlags{RetentionDays: 14})()
	if err != nil || !strings.Contains(out, `content="14"`) {
		t.Fatalf("render: %v\n%s", err, out)
	}
	if _, err := consoleLoader(t.TempDir(), consoleFlags{})(); err == nil {
		t.Fatal("missing index.html accepted")
	}
}

func TestFreeBytesOnTemp(t *testing.T) {
	n, err := freeBytes(t.TempDir())
	if err != nil || n == 0 {
		t.Fatalf("freeBytes: %d %v", n, err)
	}
}
