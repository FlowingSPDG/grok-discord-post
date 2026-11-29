package webhook

import (
	"fmt"
	"net/url"
	"regexp"
	"strings"

	"github.com/disgoorg/snowflake/v2"
)

// EnvWebhookURL is the only accepted source of the webhook URL.
const EnvWebhookURL = "DISCORD_WEBHOOK_URL"

const redactedWebhook = "https://discord.webhook/REDACTED"

var (
	snowflakePattern = regexp.MustCompile(`^[0-9]{1,20}$`)
	tokenPattern     = regexp.MustCompile(`^[A-Za-z0-9_-]{1,256}$`)
	apiVersion       = regexp.MustCompile(`^v[0-9]+$`)
)

// ValidateURL reports whether raw is an https Discord incoming-webhook URL.
// The URL itself is never included in the error.
// An optional thread_id query parameter is preserved for forum channels.
func ValidateURL(raw string) error {
	if strings.TrimSpace(raw) == "" {
		return fmt.Errorf("%w: %s is not set", ErrConfig, EnvWebhookURL)
	}
	if !webhookURLValid(raw) {
		return fmt.Errorf("%w: %s is not a Discord webhook URL", ErrConfig, EnvWebhookURL)
	}
	return nil
}

func webhookURLValid(raw string) bool {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Scheme != "https" || u.User != nil || u.Hostname() == "" || u.Fragment != "" {
		return false
	}
	if port := u.Port(); port != "" && port != "443" {
		return false
	}
	switch strings.ToLower(u.Hostname()) {
	case "discord.com", "discordapp.com",
		"canary.discord.com", "ptb.discord.com",
		"canary.discordapp.com", "ptb.discordapp.com":
	default:
		return false
	}
	id, token, ok := webhookPath(u.EscapedPath())
	if !ok || !snowflakePattern.MatchString(id) || !tokenPattern.MatchString(token) {
		return false
	}
	q := u.Query()
	for key := range q {
		// wait is overwritten at send time. thread_id targets a forum thread.
		if key != "thread_id" && key != "wait" {
			return false
		}
	}
	ids := q["thread_id"]
	if len(ids) > 1 {
		return false
	}
	if len(ids) == 1 && !snowflakePattern.MatchString(ids[0]) {
		return false
	}
	return true
}

func webhookPath(path string) (id, token string, ok bool) {
	path = strings.TrimSuffix(path, "/")
	segs := strings.Split(path, "/")
	switch {
	case len(segs) == 5 && segs[0] == "" && segs[1] == "api" && segs[2] == "webhooks":
		return segs[3], segs[4], true
	case len(segs) == 6 && segs[0] == "" && segs[1] == "api" && apiVersion.MatchString(segs[2]) && segs[3] == "webhooks":
		return segs[4], segs[5], true
	default:
		return "", "", false
	}
}

type webhookEndpoint struct {
	id     snowflake.ID
	token  string
	thread snowflake.ID
}

func parseEndpoint(raw string) (webhookEndpoint, error) {
	if err := ValidateURL(raw); err != nil {
		return webhookEndpoint{}, err
	}
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return webhookEndpoint{}, fmt.Errorf("%w: %s is not a Discord webhook URL", ErrConfig, EnvWebhookURL)
	}
	idText, token, ok := webhookPath(u.EscapedPath())
	if !ok {
		return webhookEndpoint{}, fmt.Errorf("%w: %s is not a Discord webhook URL", ErrConfig, EnvWebhookURL)
	}
	id, err := snowflake.Parse(idText)
	if err != nil {
		return webhookEndpoint{}, fmt.Errorf("%w: %s is not a Discord webhook URL", ErrConfig, EnvWebhookURL)
	}
	var thread snowflake.ID
	if rawThread := u.Query().Get("thread_id"); rawThread != "" {
		thread, err = snowflake.Parse(rawThread)
		if err != nil {
			return webhookEndpoint{}, fmt.Errorf("%w: %s is not a Discord webhook URL", ErrConfig, EnvWebhookURL)
		}
	}
	return webhookEndpoint{id: id, token: token, thread: thread}, nil
}

// redact removes the webhook URL and its token from a message.
func redact(msg, webhookURL, token string) string {
	msg = scrub(msg, webhookURL)
	if len(token) >= 8 {
		msg = strings.ReplaceAll(msg, token, "REDACTED")
	}
	return msg
}

// scrub removes the webhook URL and its token from a message.
func scrub(msg, webhookURL string) string {
	if webhookURL != "" {
		msg = strings.ReplaceAll(msg, webhookURL, redactedWebhook)
		msg = strings.ReplaceAll(msg, strings.TrimSpace(webhookURL), redactedWebhook)
		if u, err := url.Parse(strings.TrimSpace(webhookURL)); err == nil {
			if _, token, ok := webhookPath(u.EscapedPath()); ok && len(token) >= 8 {
				msg = strings.ReplaceAll(msg, token, "REDACTED")
			}
		}
	}
	return msg
}
