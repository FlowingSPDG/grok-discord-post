// Package cli is the discord-post command.
package cli

import (
	"bytes"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"regexp"
	"strings"
	"syscall"

	"github.com/FlowingSPDG/grok-discord-post/internal/webhook"
)

const (
	// ExitOK means the message was sent, or a dry run validated it.
	ExitOK = 0
	// ExitInvalid means the input or the message failed validation.
	ExitInvalid = 1
	// ExitConfig means DISCORD_WEBHOOK_URL is missing or not a webhook URL.
	ExitConfig = 2
	// ExitRejected means Discord returned an HTTP 4xx other than 429.
	ExitRejected = 3
	// ExitTransport means a network error, HTTP 5xx, or a rate limit that outlasted the retries.
	ExitTransport = 4
)

const maxInputBytes = 1 << 20

var messageIDPattern = regexp.MustCompile(`^[0-9]{1,20}$`)

// Run executes the CLI and returns a process exit code.
// The webhook URL is read only from the environment named by webhook.EnvWebhookURL.
func Run(args []string, getenv func(string) string, stdin io.Reader, stdout, stderr io.Writer) int {
	if getenv == nil {
		getenv = os.Getenv
	}
	fs := flag.NewFlagSet("discord-post", flag.ContinueOnError)
	fs.SetOutput(stderr)
	file := fs.String("file", "", "read a JSON message from this path; - means stdin")
	content := fs.String("content", "", "send this plain-text content")
	dry := fs.Bool("dry-run", false, "validate and print the JSON payload without sending")
	fs.Usage = func() {
		fmt.Fprintf(fs.Output(), `discord-post posts one message to a Discord incoming webhook.

The webhook URL is read from %s. It is never accepted as a flag or argument.

Usage:
  discord-post --content "text"
  discord-post --file message.json
  discord-post < message.json
  discord-post --dry-run --file message.json

`, webhook.EnvWebhookURL)
		fs.PrintDefaults()
	}
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return ExitOK
		}
		return ExitInvalid
	}
	if fs.NArg() != 0 {
		fmt.Fprintln(stderr, "invalid message: unexpected arguments; set the webhook URL with "+webhook.EnvWebhookURL)
		return ExitInvalid
	}
	if *file != "" && *content != "" {
		return fail(stderr, fmt.Errorf("%w: --file and --content are mutually exclusive", webhook.ErrInvalid))
	}

	msg, err := readMessage(*file, *content, stdin)
	if err != nil {
		return fail(stderr, err)
	}
	if err := webhook.Prepare(msg); err != nil {
		return fail(stderr, err)
	}

	rawURL := strings.TrimSpace(getenv(webhook.EnvWebhookURL))
	// Sending always needs a webhook URL. A dry run checks it only when it is
	// set, so an invalid URL fails before the payload is printed.
	if !*dry || rawURL != "" {
		if err := webhook.ValidateURL(rawURL); err != nil {
			return fail(stderr, err)
		}
	}

	body, err := webhook.Marshal(msg, *dry)
	if err != nil {
		return fail(stderr, err)
	}
	if *dry {
		if _, err := stdout.Write(body); err != nil {
			return fail(stderr, fmt.Errorf("%w: write stdout: %v", webhook.ErrTransport, err))
		}
		return ExitOK
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	result, err := webhook.NewSender().Send(ctx, rawURL, body)
	if err != nil {
		return fail(stderr, err)
	}
	if messageIDPattern.MatchString(result.ID) {
		fmt.Fprintf(stdout, "posted %s\n", result.ID)
	} else {
		fmt.Fprintln(stdout, "posted")
	}
	return ExitOK
}

// Code maps an error to an exit code.
func Code(err error) int {
	switch {
	case err == nil:
		return ExitOK
	case errors.Is(err, webhook.ErrConfig):
		return ExitConfig
	case errors.Is(err, webhook.ErrRejected):
		return ExitRejected
	case errors.Is(err, webhook.ErrTransport):
		return ExitTransport
	default:
		return ExitInvalid
	}
}

func fail(w io.Writer, err error) int {
	fmt.Fprintln(w, err.Error())
	return Code(err)
}

func readMessage(file, content string, stdin io.Reader) (*webhook.Message, error) {
	if content != "" {
		return &webhook.Message{Content: content}, nil
	}
	if (file == "" || file == "-") && stdinIsTerminal(stdin) {
		return nil, fmt.Errorf("%w: no message input; use --content, --file, or pipe JSON on stdin", webhook.ErrInvalid)
	}
	if file == "" || file == "-" {
		return readJSON(stdin)
	}
	f, err := os.Open(file)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", webhook.ErrInvalid, err)
	}
	defer f.Close()
	return readJSON(f)
}

func readJSON(r io.Reader) (*webhook.Message, error) {
	data, err := io.ReadAll(io.LimitReader(r, maxInputBytes+1))
	if err != nil {
		return nil, fmt.Errorf("%w: read input: %v", webhook.ErrInvalid, err)
	}
	if len(data) > maxInputBytes {
		return nil, fmt.Errorf("%w: input exceeds %d bytes", webhook.ErrInvalid, maxInputBytes)
	}
	if len(bytes.TrimSpace(data)) == 0 {
		return nil, fmt.Errorf("%w: empty input", webhook.ErrInvalid)
	}
	return webhook.Parse(bytes.NewReader(data))
}

func stdinIsTerminal(r io.Reader) bool {
	f, ok := r.(*os.File)
	if !ok {
		return false
	}
	info, err := f.Stat()
	if err != nil {
		return false
	}
	return info.Mode()&os.ModeCharDevice != 0
}
