package webhook

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"time"
	"unicode/utf8"

	"github.com/disgoorg/disgo/rest"
	"github.com/disgoorg/disgo/webhook"
)

const (
	defaultTimeout    = 30 * time.Second
	defaultMax5xx     = 3
	discordAPIVersion = "10"
)

// Sender posts a prepared message with disgo's webhook client.
// disgo retries HTTP 429. This sender retries network errors and HTTP 5xx,
// which disgo returns immediately.
type Sender struct {
	// APIURL overrides the Discord API origin. Tests point it at httptest.
	APIURL        string
	HTTPClient    *http.Client
	Sleep         func(time.Duration)
	Backoff       func(retry int) time.Duration
	Max5xxRetries int
	Max429Retries int
}

// NewSender returns a sender with production timeouts and retry bounds.
func NewSender() *Sender {
	return &Sender{}
}

// Send posts msg with wait=true. The returned id is the created message id.
func (s *Sender) Send(ctx context.Context, webhookURL string, msg Message) (string, error) {
	if s == nil {
		s = NewSender()
	}
	endpoint, err := parseEndpoint(webhookURL)
	if err != nil {
		return "", err
	}
	client := s.client(endpoint)
	defer client.Close(ctx)

	attempt := 0
	for {
		if err := ctx.Err(); err != nil {
			return "", transportf(webhookURL, endpoint.token, "%v", err)
		}
		created, err := client.CreateMessage(msg, rest.CreateWebhookMessageParams{
			Wait:     true,
			ThreadID: endpoint.thread,
		})
		if err == nil {
			if created == nil {
				return "", nil
			}
			return created.ID.String(), nil
		}
		if !retryable(err) || attempt >= s.max5xx() {
			return "", classify(err, webhookURL, endpoint.token)
		}
		attempt++
		if err := s.wait(ctx, s.backoff(attempt)); err != nil {
			return "", err
		}
	}
}

func (s *Sender) client(endpoint webhookEndpoint) *webhook.Client {
	silent := slog.New(slog.DiscardHandler)
	httpClient := s.HTTPClient
	if httpClient == nil {
		httpClient = &http.Client{
			Timeout: defaultTimeout,
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		}
	}
	opts := []rest.ClientConfigOpt{
		rest.WithLogger(silent),
		rest.WithHTTPClient(httpClient),
		rest.WithRateLimiterConfigOpts(
			rest.WithRateLimiterLogger(silent),
			rest.WithMaxRetries(s.max429()),
		),
	}
	if s.APIURL != "" {
		opts = append(opts, rest.WithURL(s.APIURL+"/api/v"+discordAPIVersion))
	}
	return webhook.New(endpoint.id, endpoint.token,
		webhook.WithLogger(silent),
		webhook.WithDefaultAllowedMentions(emptyMentions()),
		webhook.WithRestClientConfigOpts(opts...),
	)
}

func (s *Sender) wait(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return nil
	}
	if s != nil && s.Sleep != nil {
		s.Sleep(d)
		if err := ctx.Err(); err != nil {
			return transportf("", "", "%v", err)
		}
		return nil
	}
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return transportf("", "", "%v", ctx.Err())
	case <-timer.C:
		return nil
	}
}

func (s *Sender) max5xx() int {
	if s == nil || s.Max5xxRetries <= 0 {
		return defaultMax5xx
	}
	return s.Max5xxRetries
}

func (s *Sender) max429() int {
	if s == nil || s.Max429Retries <= 0 {
		return 3
	}
	return s.Max429Retries
}

func (s *Sender) backoff(retry int) time.Duration {
	if s != nil && s.Backoff != nil {
		return s.Backoff(retry)
	}
	return defaultBackoff(retry)
}

func defaultBackoff(retry int) time.Duration {
	if retry < 1 {
		retry = 1
	}
	if retry > 5 {
		retry = 5
	}
	d := (200 * time.Millisecond) << (retry - 1)
	if d <= 0 || d > 5*time.Second {
		return 5 * time.Second
	}
	return d
}

func retryable(err error) bool {
	var restErr *rest.Error
	if !errors.As(err, &restErr) {
		return true
	}
	if restErr.Response == nil {
		return false
	}
	code := restErr.Response.StatusCode
	return code >= 500 || code == http.StatusRequestTimeout
}

func classify(err error, webhookURL, token string) error {
	var restErr *rest.Error
	if errors.As(err, &restErr) && restErr.Response != nil {
		code := restErr.Response.StatusCode
		body := oneLine(restErr.RsBody, webhookURL, token)
		if code == http.StatusTooManyRequests {
			return fmt.Errorf("%w: HTTP 429: %s", ErrTransport, body)
		}
		if code >= 500 || code == http.StatusRequestTimeout {
			return fmt.Errorf("%w: HTTP %d: %s", ErrTransport, code, body)
		}
		if code >= 400 {
			return fmt.Errorf("%w: HTTP %d: %s", ErrRejected, code, body)
		}
	}
	return transportf(webhookURL, token, "%v", err)
}

func transportf(webhookURL, token, format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrTransport, redact(fmt.Sprintf(format, args...), webhookURL, token))
}

func oneLine(body []byte, webhookURL, token string) string {
	s := redact(string(bytes.Join(bytes.Fields(body), []byte(" "))), webhookURL, token)
	if utf8.RuneCountInString(s) <= 300 {
		return s
	}
	return string([]rune(s)[:300]) + "..."
}
