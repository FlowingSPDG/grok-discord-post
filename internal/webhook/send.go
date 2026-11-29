package webhook

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	defaultTimeout      = 30 * time.Second
	defaultMax429       = 3
	defaultMax5xx       = 3
	defaultMaxRetryWait = 30 * time.Second
	userAgent           = "grok-discord-post (+https://github.com/FlowingSPDG/grok-discord-post)"
)

// Result is the part of a wait=true response that is safe to print.
type Result struct {
	ID        string
	ChannelID string
}

// Sender posts an already-encoded JSON body. A nil client uses a 30s timeout
// and does not follow redirects.
type Sender struct {
	Client        *http.Client
	Sleep         func(time.Duration)
	Backoff       func(retry int) time.Duration
	Max429Retries int
	Max5xxRetries int
	MaxRetryAfter time.Duration
}

// NewSender returns a sender with production retry defaults.
func NewSender() *Sender {
	return &Sender{Client: defaultHTTPClient()}
}

func defaultHTTPClient() *http.Client {
	return &http.Client{
		Timeout: defaultTimeout,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}

// Send posts body to the webhook with wait=true. HTTP 429 waits for retry_after,
// bounded by Max429Retries and MaxRetryAfter. Transient 5xx responses and
// network errors are retried with backoff. Other 4xx responses are not retried.
func (s *Sender) Send(ctx context.Context, webhookURL string, body []byte) (Result, error) {
	if s == nil {
		s = NewSender()
	}
	endpoint, err := withWait(webhookURL)
	if err != nil {
		return Result{}, transportf(webhookURL, "", "parse webhook URL: %v", err)
	}
	client := s.Client
	if client == nil {
		client = defaultHTTPClient()
	}

	attempt5xx := 0
	attempt429 := 0
	for {
		if err := ctx.Err(); err != nil {
			return Result{}, transportf(webhookURL, endpoint, "%v", err)
		}
		status, respBody, hdr, reqErr := s.post(ctx, client, endpoint, body)
		if reqErr != nil && status == 0 {
			attempt5xx++
			if attempt5xx > s.max5xx() {
				return Result{}, transportf(webhookURL, endpoint, "after %d retries: %v", s.max5xx(), reqErr)
			}
			if err := s.wait(ctx, s.backoff(attempt5xx)); err != nil {
				return Result{}, err
			}
			continue
		}
		if status >= 200 && status < 300 {
			return parseResult(respBody), nil
		}
		if status == http.StatusTooManyRequests {
			attempt429++
			delay, delayErr := retryDelay(respBody, hdr, s.maxRetryAfter())
			if delayErr != nil {
				return Result{}, transportf(webhookURL, endpoint, "HTTP 429: %v", delayErr)
			}
			if attempt429 > s.max429() {
				return Result{}, transportf(webhookURL, endpoint, "HTTP 429 after %d retries: %s", s.max429(), oneLine(respBody, webhookURL))
			}
			if err := s.wait(ctx, delay); err != nil {
				return Result{}, err
			}
			continue
		}
		if status >= 500 || status == http.StatusRequestTimeout {
			attempt5xx++
			if attempt5xx > s.max5xx() {
				return Result{}, transportf(webhookURL, endpoint, "HTTP %d after %d retries: %s", status, s.max5xx(), oneLine(respBody, webhookURL))
			}
			if err := s.wait(ctx, s.backoff(attempt5xx)); err != nil {
				return Result{}, err
			}
			continue
		}
		return Result{}, fmt.Errorf("%w: HTTP %d: %s", ErrRejected, status, oneLine(respBody, webhookURL))
	}
}

func (s *Sender) post(ctx context.Context, client *http.Client, endpoint string, body []byte) (int, []byte, http.Header, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return 0, nil, nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", userAgent)
	resp, err := client.Do(req)
	if err != nil {
		return 0, nil, nil, err
	}
	defer resp.Body.Close()
	respBody, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return resp.StatusCode, respBody, resp.Header.Clone(), err
	}
	return resp.StatusCode, respBody, resp.Header.Clone(), nil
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

func (s *Sender) max429() int {
	if s == nil || s.Max429Retries <= 0 {
		return defaultMax429
	}
	return s.Max429Retries
}

func (s *Sender) max5xx() int {
	if s == nil || s.Max5xxRetries <= 0 {
		return defaultMax5xx
	}
	return s.Max5xxRetries
}

func (s *Sender) maxRetryAfter() time.Duration {
	if s == nil || s.MaxRetryAfter <= 0 {
		return defaultMaxRetryWait
	}
	return s.MaxRetryAfter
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

func withWait(raw string) (string, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return "", err
	}
	q := u.Query()
	q.Set("wait", "true")
	u.RawQuery = q.Encode()
	return u.String(), nil
}

func parseResult(body []byte) Result {
	var msg struct {
		ID        string `json:"id"`
		ChannelID string `json:"channel_id"`
	}
	if err := json.Unmarshal(body, &msg); err != nil {
		return Result{}
	}
	return Result{ID: msg.ID, ChannelID: msg.ChannelID}
}

// retryDelay reads Discord's retry_after (seconds) from the JSON body, then
// the Retry-After and X-RateLimit-Reset-After headers. A delay above cap is an error.
func retryDelay(body []byte, hdr http.Header, cap time.Duration) (time.Duration, error) {
	seconds, ok := retryAfterSeconds(body, hdr)
	if !ok {
		seconds = 1
	}
	if math.IsNaN(seconds) || math.IsInf(seconds, 0) || seconds < 0 {
		seconds = 1
	}
	if seconds > cap.Seconds() {
		return 0, fmt.Errorf("retry_after %.3fs exceeds cap %s", seconds, cap)
	}
	d := time.Duration(seconds * float64(time.Second))
	if d <= 0 {
		// Discord documents retry_after 0 as "retry after a short delay".
		d = 250 * time.Millisecond
	}
	return d, nil
}

func retryAfterSeconds(body []byte, hdr http.Header) (float64, bool) {
	var parsed struct {
		RetryAfter *float64 `json:"retry_after"`
	}
	if json.Unmarshal(body, &parsed) == nil && parsed.RetryAfter != nil {
		return *parsed.RetryAfter, true
	}
	for _, key := range []string{"Retry-After", "X-RateLimit-Reset-After"} {
		v := hdr.Get(key)
		if v == "" {
			continue
		}
		f, err := strconv.ParseFloat(v, 64)
		if err == nil {
			return f, true
		}
	}
	return 0, false
}

func transportf(webhookURL, endpoint, format string, args ...any) error {
	msg := fmt.Sprintf(format, args...)
	if endpoint != "" {
		msg = strings.ReplaceAll(msg, endpoint, redactedWebhook)
	}
	return fmt.Errorf("%w: %s", ErrTransport, scrub(msg, webhookURL))
}

func oneLine(body []byte, webhookURL string) string {
	s := scrub(string(bytes.Join(bytes.Fields(body), []byte(" "))), webhookURL)
	if utf8.RuneCountInString(s) <= 300 {
		return s
	}
	rs := []rune(s)
	return string(rs[:300]) + "..."
}
