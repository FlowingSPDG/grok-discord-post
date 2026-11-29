// Package webhook builds, validates, and posts Discord Execute Webhook messages.
// Limits follow the current Discord developer documentation for message content,
// embed objects, and allowed mentions.
package webhook

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

const (
	maxContent          = 2000
	maxEmbeds           = 10
	maxEmbedTitle       = 256
	maxEmbedDescription = 4096
	maxEmbedFields      = 25
	maxFieldName        = 256
	maxFieldValue       = 1024
	maxFooterText       = 2048
	maxAuthorName       = 256
	maxEmbedText        = 6000
	maxUsername         = 80
	maxMentionIDs       = 100
	maxEmbedColor       = 0xFFFFFF
)

// Sentinel errors distinguish exit conditions. Callers should use errors.Is.
var (
	ErrInvalid   = errors.New("invalid message")
	ErrConfig    = errors.New("configuration error")
	ErrRejected  = errors.New("discord rejected the message")
	ErrTransport = errors.New("discord request failed")
)

// Message is the JSON body of POST /webhooks/{id}/{token}.
// Unknown fields are rejected so a typo cannot be sent to Discord.
type Message struct {
	Content         string           `json:"content,omitempty"`
	Username        string           `json:"username,omitempty"`
	AvatarURL       string           `json:"avatar_url,omitempty"`
	TTS             bool             `json:"tts,omitempty"`
	Embeds          []Embed          `json:"embeds,omitempty"`
	AllowedMentions *AllowedMentions `json:"allowed_mentions,omitempty"`
}

// Embed is a rich embed. Webhook embeds are always type "rich"; type, provider,
// video, and image dimensions are not accepted.
type Embed struct {
	Title       string       `json:"title,omitempty"`
	Description string       `json:"description,omitempty"`
	URL         string       `json:"url,omitempty"`
	Timestamp   string       `json:"timestamp,omitempty"`
	Color       *int         `json:"color,omitempty"`
	Footer      *EmbedFooter `json:"footer,omitempty"`
	Image       *EmbedMedia  `json:"image,omitempty"`
	Thumbnail   *EmbedMedia  `json:"thumbnail,omitempty"`
	Author      *EmbedAuthor `json:"author,omitempty"`
	Fields      []EmbedField `json:"fields,omitempty"`
}

// EmbedFooter is the footer line of an embed.
type EmbedFooter struct {
	Text    string `json:"text"`
	IconURL string `json:"icon_url,omitempty"`
}

// EmbedAuthor is the author line of an embed.
type EmbedAuthor struct {
	Name    string `json:"name"`
	URL     string `json:"url,omitempty"`
	IconURL string `json:"icon_url,omitempty"`
}

// EmbedMedia is an embed image or thumbnail. Only http(s) and attachment:// URLs are valid.
type EmbedMedia struct {
	URL string `json:"url"`
}

// EmbedField is one name/value row. At most 25 are allowed on an embed.
type EmbedField struct {
	Name   string `json:"name"`
	Value  string `json:"value"`
	Inline bool   `json:"inline,omitempty"`
}

// AllowedMentions controls which mentions notify people.
// A nil Parse is normalized to an empty list, which notifies nobody.
type AllowedMentions struct {
	Parse       []string `json:"parse"`
	Roles       []string `json:"roles,omitempty"`
	Users       []string `json:"users,omitempty"`
	RepliedUser bool     `json:"replied_user,omitempty"`
}

// Parse reads one JSON message. Unknown fields, a second JSON value, and
// invalid JSON are errors.
func Parse(r io.Reader) (*Message, error) {
	dec := json.NewDecoder(r)
	dec.DisallowUnknownFields()
	var msg Message
	if err := dec.Decode(&msg); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalid, err)
	}
	var extra json.RawMessage
	if err := dec.Decode(&extra); err != io.EOF {
		if err == nil {
			return nil, fmt.Errorf("%w: extra JSON value after message", ErrInvalid)
		}
		return nil, fmt.Errorf("%w: %v", ErrInvalid, err)
	}
	return &msg, nil
}

// Prepare normalizes msg in place, then checks Discord's limits.
// Normalization is idempotent: surrounding whitespace on names and URLs is
// removed, blank content is cleared, and omitted allowed_mentions becomes parse: [].
func Prepare(msg *Message) error {
	if msg == nil {
		return fmt.Errorf("%w: message is nil", ErrInvalid)
	}
	normalize(msg)
	if problems := validate(msg); len(problems) > 0 {
		return fmt.Errorf("%w: %s", ErrInvalid, strings.Join(problems, "; "))
	}
	return nil
}

// Marshal encodes a message as JSON. HTML characters are left as-is so URLs
// round-trip. Marshal calls normalize so allowed_mentions is always present.
func Marshal(msg *Message, indent bool) ([]byte, error) {
	if msg == nil {
		return nil, fmt.Errorf("%w: message is nil", ErrInvalid)
	}
	normalize(msg)
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if indent {
		enc.SetIndent("", "  ")
	}
	if err := enc.Encode(msg); err != nil {
		return nil, fmt.Errorf("%w: encode payload: %v", ErrInvalid, err)
	}
	return buf.Bytes(), nil
}

func normalize(msg *Message) {
	if strings.TrimSpace(msg.Content) == "" {
		msg.Content = ""
	}
	msg.Username = strings.TrimSpace(msg.Username)
	msg.AvatarURL = strings.TrimSpace(msg.AvatarURL)
	if msg.AllowedMentions == nil {
		msg.AllowedMentions = &AllowedMentions{}
	}
	if msg.AllowedMentions.Parse == nil {
		msg.AllowedMentions.Parse = []string{}
	}
	for i := range msg.Embeds {
		e := &msg.Embeds[i]
		e.URL = strings.TrimSpace(e.URL)
		e.Timestamp = strings.TrimSpace(e.Timestamp)
		if e.Author != nil {
			e.Author.URL = strings.TrimSpace(e.Author.URL)
			e.Author.IconURL = strings.TrimSpace(e.Author.IconURL)
		}
		if e.Footer != nil {
			e.Footer.IconURL = strings.TrimSpace(e.Footer.IconURL)
		}
		if e.Image != nil {
			e.Image.URL = strings.TrimSpace(e.Image.URL)
		}
		if e.Thumbnail != nil {
			e.Thumbnail.URL = strings.TrimSpace(e.Thumbnail.URL)
		}
	}
}

// runeLen counts Unicode code points. Message content is measured this way.
func runeLen(s string) int {
	return utf8.RuneCountInString(s)
}

// embedLen counts Unicode code points after trimming surrounding whitespace.
// Discord's embed limits exclude that whitespace.
func embedLen(s string) int {
	return utf8.RuneCountInString(strings.TrimSpace(s))
}

func validate(msg *Message) []string {
	var problems []string
	add := func(format string, args ...any) {
		problems = append(problems, fmt.Sprintf(format, args...))
	}

	if msg.Content == "" && len(msg.Embeds) == 0 {
		add("message needs content or at least one embed")
	}
	if n := runeLen(msg.Content); n > maxContent {
		add("content is %d characters; limit is %d", n, maxContent)
	}
	if msg.Username != "" {
		if n := runeLen(msg.Username); n > maxUsername {
			add("username is %d characters; limit is %d", n, maxUsername)
		}
		lower := strings.ToLower(msg.Username)
		if strings.Contains(lower, "clyde") || strings.Contains(lower, "discord") {
			add("username must not contain %q or %q", "clyde", "discord")
		}
		for _, r := range msg.Username {
			if unicode.IsControl(r) {
				add("username contains a control character")
				break
			}
		}
	}
	if msg.AvatarURL != "" && !isHTTPURL(msg.AvatarURL) {
		add("avatar_url must be an http(s) URL")
	}
	if len(msg.Embeds) > maxEmbeds {
		add("embeds has %d items; limit is %d", len(msg.Embeds), maxEmbeds)
	}

	total := 0
	for i := range msg.Embeds {
		total += validateEmbed(&msg.Embeds[i], i, add)
	}
	if len(msg.Embeds) > 0 && total > maxEmbedText {
		add("embed text is %d characters; limit is %d across all embeds", total, maxEmbedText)
	}
	problems = append(problems, validateMentions(msg.AllowedMentions)...)
	return problems
}

func validateEmbed(e *Embed, i int, add func(string, ...any)) int {
	title := embedLen(e.Title)
	desc := embedLen(e.Description)
	if title > maxEmbedTitle {
		add("embeds[%d].title is %d characters; limit is %d", i, title, maxEmbedTitle)
	}
	if desc > maxEmbedDescription {
		add("embeds[%d].description is %d characters; limit is %d", i, desc, maxEmbedDescription)
	}
	if e.URL != "" && !isHTTPURL(e.URL) {
		add("embeds[%d].url must be an http(s) URL", i)
	}
	if e.Timestamp != "" && !validTimestamp(e.Timestamp) {
		add("embeds[%d].timestamp must be RFC3339", i)
	}
	if e.Color != nil && (*e.Color < 0 || *e.Color > maxEmbedColor) {
		add("embeds[%d].color must be between 0 and %d", i, maxEmbedColor)
	}

	text := title + desc
	if e.Footer != nil {
		n := embedLen(e.Footer.Text)
		text += n
		if n == 0 {
			add("embeds[%d].footer.text is empty", i)
		} else if n > maxFooterText {
			add("embeds[%d].footer.text is %d characters; limit is %d", i, n, maxFooterText)
		}
		if e.Footer.IconURL != "" && !isAssetURL(e.Footer.IconURL) {
			add("embeds[%d].footer.icon_url must be an http(s) or attachment URL", i)
		}
	}
	if e.Author != nil {
		n := embedLen(e.Author.Name)
		text += n
		if n == 0 {
			add("embeds[%d].author.name is empty", i)
		} else if n > maxAuthorName {
			add("embeds[%d].author.name is %d characters; limit is %d", i, n, maxAuthorName)
		}
		if e.Author.URL != "" && !isHTTPURL(e.Author.URL) {
			add("embeds[%d].author.url must be an http(s) URL", i)
		}
		if e.Author.IconURL != "" && !isAssetURL(e.Author.IconURL) {
			add("embeds[%d].author.icon_url must be an http(s) or attachment URL", i)
		}
	}
	if len(e.Fields) > maxEmbedFields {
		add("embeds[%d] has %d fields; limit is %d", i, len(e.Fields), maxEmbedFields)
	}
	for fi := range e.Fields {
		f := &e.Fields[fi]
		name := embedLen(f.Name)
		value := embedLen(f.Value)
		text += name + value
		if name == 0 {
			add("embeds[%d].fields[%d].name is empty", i, fi)
		} else if name > maxFieldName {
			add("embeds[%d].fields[%d].name is %d characters; limit is %d", i, fi, name, maxFieldName)
		}
		if value == 0 {
			add("embeds[%d].fields[%d].value is empty", i, fi)
		} else if value > maxFieldValue {
			add("embeds[%d].fields[%d].value is %d characters; limit is %d", i, fi, value, maxFieldValue)
		}
	}
	if e.Image != nil {
		if e.Image.URL == "" {
			add("embeds[%d].image.url is empty", i)
		} else if !isAssetURL(e.Image.URL) {
			add("embeds[%d].image.url must be an http(s) or attachment URL", i)
		}
	}
	if e.Thumbnail != nil {
		if e.Thumbnail.URL == "" {
			add("embeds[%d].thumbnail.url is empty", i)
		} else if !isAssetURL(e.Thumbnail.URL) {
			add("embeds[%d].thumbnail.url must be an http(s) or attachment URL", i)
		}
	}
	if !embedHasBody(e) {
		add("embeds[%d] is empty", i)
	}
	return text
}

func embedHasBody(e *Embed) bool {
	if embedLen(e.Title) > 0 || embedLen(e.Description) > 0 {
		return true
	}
	if e.Author != nil && embedLen(e.Author.Name) > 0 {
		return true
	}
	if e.Footer != nil && embedLen(e.Footer.Text) > 0 {
		return true
	}
	if len(e.Fields) > 0 {
		return true
	}
	if e.Image != nil && e.Image.URL != "" {
		return true
	}
	if e.Thumbnail != nil && e.Thumbnail.URL != "" {
		return true
	}
	return false
}

func validateMentions(a *AllowedMentions) []string {
	var problems []string
	add := func(format string, args ...any) {
		problems = append(problems, fmt.Sprintf(format, args...))
	}
	if a == nil || a.Parse == nil {
		add("allowed_mentions.parse must be an array")
		return problems
	}
	seen := make(map[string]bool, len(a.Parse))
	for _, kind := range a.Parse {
		switch kind {
		case "users", "roles", "everyone":
		default:
			add("allowed_mentions.parse contains unknown type %q", kind)
			continue
		}
		if seen[kind] {
			add("allowed_mentions.parse lists %q more than once", kind)
			continue
		}
		seen[kind] = true
	}
	if seen["users"] && len(a.Users) > 0 {
		add("allowed_mentions lists %q in parse and also lists user ids", "users")
	}
	if seen["roles"] && len(a.Roles) > 0 {
		add("allowed_mentions lists %q in parse and also lists role ids", "roles")
	}
	problems = append(problems, validateSnowflakes("users", a.Users)...)
	problems = append(problems, validateSnowflakes("roles", a.Roles)...)
	return problems
}

func validateSnowflakes(field string, ids []string) []string {
	var problems []string
	if len(ids) > maxMentionIDs {
		problems = append(problems, fmt.Sprintf("allowed_mentions.%s has %d ids; limit is %d", field, len(ids), maxMentionIDs))
	}
	for i, id := range ids {
		if !snowflakePattern.MatchString(id) {
			problems = append(problems, fmt.Sprintf("allowed_mentions.%s[%d] is not a snowflake", field, i))
		}
	}
	return problems
}

func validTimestamp(s string) bool {
	// Discord documents an ISO8601 timestamp. RFC3339Nano accepts a zone offset
	// and an optional fractional second, which covers those values.
	_, err := time.Parse(time.RFC3339Nano, s)
	return err == nil
}

func isHTTPURL(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || u.User != nil {
		return false
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "https" && scheme != "http" {
		return false
	}
	return u.Hostname() != ""
}

func isAssetURL(raw string) bool {
	if isHTTPURL(raw) {
		return true
	}
	u, err := url.Parse(raw)
	if err != nil || u.User != nil || !strings.EqualFold(u.Scheme, "attachment") {
		return false
	}
	name := u.Hostname()
	if name == "" {
		name = strings.TrimPrefix(u.Opaque, "//")
	}
	return name != "" && !strings.ContainsAny(name, "/\\")
}
