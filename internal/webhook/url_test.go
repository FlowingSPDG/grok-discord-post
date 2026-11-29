package webhook

import (
	"strings"
	"testing"
)

func TestValidateURL(t *testing.T) {
	const token = "superSecretToken_1"
	valid := []string{
		"https://discord.com/api/webhooks/123/" + token,
		"https://discordapp.com/api/webhooks/123/" + token + "/",
		"https://canary.discord.com/api/webhooks/123/" + token,
		"https://ptb.discordapp.com/api/webhooks/123/" + token,
		"https://discord.com/api/v10/webhooks/123/" + token,
		"https://discord.com/api/webhooks/123/" + token + "?thread_id=99",
		"https://discord.com/api/webhooks/123/" + token + "?wait=true",
		"  https://Discord.com/api/webhooks/123/" + token + "  ",
	}
	for _, raw := range valid {
		if err := ValidateURL(raw); err != nil {
			t.Errorf("rejected %s: %v", raw, err)
		}
	}

	invalid := []string{
		"",
		"   ",
		"http://discord.com/api/webhooks/123/" + token,
		"https://user:pass@discord.com/api/webhooks/123/" + token,
		"https://evil.example/api/webhooks/123/" + token,
		"https://discord.com.evil.example/api/webhooks/123/" + token,
		"https://discord.com/api/webhooks/abc/" + token,
		"https://discord.com/api/webhooks/123/" + token + "/slack",
		"https://discord.com/api/webhooks/123/" + token + "#frag",
		"https://discord.com:8443/api/webhooks/123/" + token,
		"https://discord.com/api/webhooks/123/" + token + "?thread_id=nope",
		"https://discord.com/api/webhooks/123/" + token + "?foo=1",
		"https://notdiscord.com/api/webhooks/123/" + token,
	}
	for _, raw := range invalid {
		err := ValidateURL(raw)
		if err == nil {
			t.Errorf("accepted %q", raw)
			continue
		}
		if !strings.Contains(err.Error(), EnvWebhookURL) {
			t.Errorf("error %v does not name %s", err, EnvWebhookURL)
		}
		if token != "" && strings.Contains(err.Error(), token) {
			t.Errorf("error contains token: %v", err)
		}
		if strings.Contains(err.Error(), "https://") {
			t.Errorf("error contains a URL: %v", err)
		}
	}

	unset := ValidateURL("").Error()
	if unset != "configuration error: DISCORD_WEBHOOK_URL is not set" {
		t.Fatal(unset)
	}
}

func TestScrubWebhook(t *testing.T) {
	const token = "superSecretToken_1"
	raw := "https://discord.com/api/webhooks/123/" + token
	msg := scrub(`Post "`+raw+`": dial tcp`, raw)
	if strings.Contains(msg, token) || strings.Contains(msg, raw) {
		t.Fatal(msg)
	}
	if !strings.Contains(msg, redactedWebhook) {
		t.Fatal(msg)
	}
}
