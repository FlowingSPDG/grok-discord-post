package cli

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/FlowingSPDG/grok-discord-post/internal/webhook"
)

func TestDryRunContent(t *testing.T) {
	var stdout, stderr bytes.Buffer
	code := Run([]string{"--dry-run", "--content", "こんにちは"}, func(string) string { return "" }, strings.NewReader(""), &stdout, &stderr)
	if code != ExitOK {
		t.Fatalf("code %d stderr %s", code, stderr.String())
	}
	var msg webhook.Message
	if err := json.Unmarshal(stdout.Bytes(), &msg); err != nil {
		t.Fatal(err)
	}
	if msg.Content != "こんにちは" {
		t.Fatalf("content %q", msg.Content)
	}
	if msg.AllowedMentions == nil || msg.AllowedMentions.Parse == nil || len(msg.AllowedMentions.Parse) != 0 {
		t.Fatalf("mentions %#v\n%s", msg.AllowedMentions, stdout.String())
	}
	if stderr.Len() != 0 {
		t.Fatal(stderr.String())
	}
}

func TestDryRunFileAndStdin(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "message.json")
	if err := os.WriteFile(path, []byte(`{"content":"from file","embeds":[{"title":"題"}]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	code := Run([]string{"--dry-run", "--file", path}, envNone, strings.NewReader(""), &stdout, &stderr)
	if code != ExitOK || !strings.Contains(stdout.String(), "from file") || !strings.Contains(stdout.String(), "題") {
		t.Fatalf("code %d\n%s\n%s", code, stdout.String(), stderr.String())
	}

	stdout.Reset()
	stderr.Reset()
	code = Run([]string{"--dry-run"}, envNone, strings.NewReader("{\"content\":\"piped\"}\n"), &stdout, &stderr)
	if code != ExitOK || !strings.Contains(stdout.String(), "piped") {
		t.Fatalf("stdin code %d %s %s", code, stdout.String(), stderr.String())
	}
}

func TestExitCodes(t *testing.T) {
	if Code(nil) != ExitOK {
		t.Fatal()
	}
	if Code(fmt.Errorf("wrap %w", webhook.ErrInvalid)) != ExitInvalid {
		t.Fatal()
	}
	if Code(fmt.Errorf("wrap %w", webhook.ErrConfig)) != ExitConfig {
		t.Fatal()
	}
	if Code(fmt.Errorf("wrap %w", webhook.ErrRejected)) != ExitRejected {
		t.Fatal()
	}
	if Code(fmt.Errorf("wrap %w", webhook.ErrTransport)) != ExitTransport {
		t.Fatal()
	}

	var stdout, stderr bytes.Buffer
	code := Run([]string{"--content", "hi"}, envNone, strings.NewReader(""), &stdout, &stderr)
	if code != ExitConfig || stdout.Len() != 0 {
		t.Fatalf("missing env code %d %s", code, stderr.String())
	}
	if !strings.Contains(stderr.String(), webhook.EnvWebhookURL) {
		t.Fatal(stderr.String())
	}

	stderr.Reset()
	secret := "https://evil.example/hook/SECRETTOKEN"
	code = Run([]string{"--content", "hi"}, func(string) string { return secret }, strings.NewReader(""), &stdout, &stderr)
	if code != ExitConfig {
		t.Fatalf("bad url code %d %s", code, stderr.String())
	}
	if strings.Contains(stderr.String(), "SECRETTOKEN") || strings.Contains(stdout.String(), "SECRETTOKEN") {
		t.Fatal(stderr.String())
	}

	stderr.Reset()
	stdout.Reset()
	code = Run([]string{"--dry-run", "--content", "hi"}, func(string) string { return secret }, strings.NewReader(""), &stdout, &stderr)
	if code != ExitConfig || stdout.Len() != 0 || strings.Contains(stderr.String(), "SECRETTOKEN") {
		t.Fatalf("dry-run bad url code %d stdout %s stderr %s", code, stdout.String(), stderr.String())
	}

	stderr.Reset()
	code = Run([]string{"https://discord.com/api/webhooks/1/SECRETTOKEN"}, envNone, strings.NewReader(""), &stdout, &stderr)
	if code != ExitInvalid || strings.Contains(stderr.String(), "SECRETTOKEN") {
		t.Fatalf("positional code %d %s", code, stderr.String())
	}

	stderr.Reset()
	code = Run([]string{"--file", "m.json", "--content", "hi"}, envNone, strings.NewReader(""), &stdout, &stderr)
	if code != ExitInvalid {
		t.Fatalf("both inputs code %d %s", code, stderr.String())
	}

	stderr.Reset()
	code = Run([]string{"--dry-run"}, envNone, strings.NewReader(`{"content":"x","nope":true}`), &stdout, &stderr)
	if code != ExitInvalid || !strings.Contains(stderr.String(), "unknown field") {
		t.Fatalf("unknown code %d %s", code, stderr.String())
	}

	stderr.Reset()
	code = Run([]string{"--content", strings.Repeat("あ", 2001)}, envNone, strings.NewReader(""), &stdout, &stderr)
	if code != ExitInvalid || !strings.Contains(stderr.String(), "2001 characters") {
		t.Fatalf("length code %d %s", code, stderr.String())
	}

	stderr.Reset()
	code = Run([]string{"--help"}, envNone, strings.NewReader(""), &stdout, &stderr)
	if code != ExitOK {
		t.Fatalf("help %d %s", code, stderr.String())
	}
}

func envNone(string) string { return "" }
