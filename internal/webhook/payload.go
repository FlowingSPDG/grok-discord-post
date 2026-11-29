package webhook

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/url"
	"strings"
	"unicode"
	"unicode/utf8"

	djson "github.com/disgoorg/json/v2"
	"github.com/disgoorg/snowflake/v2"

	"github.com/disgoorg/disgo/discord"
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

// Message is disgo's Execute Webhook body. This CLI validates it before sending.
type Message = discord.WebhookMessageCreate

// Parse reads one JSON message. Unknown fields and a second JSON value are errors.
func Parse(r io.Reader) (*Message, error) {
	data, err := io.ReadAll(r)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalid, err)
	}
	if err := rejectUnknownJSON(data); err != nil {
		return nil, err
	}
	dec := json.NewDecoder(bytes.NewReader(data))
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
// Omitted allowed_mentions becomes parse: [], so a routine post cannot ping anyone.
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

// Marshal encodes a prepared message with the same JSON library disgo sends.
func Marshal(msg *Message, indent bool) ([]byte, error) {
	if msg == nil {
		return nil, fmt.Errorf("%w: message is nil", ErrInvalid)
	}
	normalize(msg)
	raw, err := djson.Marshal(msg)
	if err != nil {
		return nil, fmt.Errorf("%w: encode payload: %v", ErrInvalid, err)
	}
	if !indent {
		return append(raw, '\n'), nil
	}
	var buf bytes.Buffer
	if err := json.Indent(&buf, raw, "", "  "); err != nil {
		return nil, fmt.Errorf("%w: encode payload: %v", ErrInvalid, err)
	}
	buf.WriteByte('\n')
	return buf.Bytes(), nil
}

func normalize(msg *Message) {
	if strings.TrimSpace(msg.Content) == "" {
		msg.Content = ""
	}
	msg.Username = strings.TrimSpace(msg.Username)
	msg.AvatarURL = strings.TrimSpace(msg.AvatarURL)
	if msg.AllowedMentions == nil {
		mentions := emptyMentions()
		msg.AllowedMentions = &mentions
	} else {
		fillMentionSlices(msg.AllowedMentions)
	}
	for i := range msg.Embeds {
		e := &msg.Embeds[i]
		e.URL = strings.TrimSpace(e.URL)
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

func emptyMentions() discord.AllowedMentions {
	return discord.AllowedMentions{
		Parse: []discord.AllowedMentionType{},
		Roles: []snowflake.ID{},
		Users: []snowflake.ID{},
	}
}

func fillMentionSlices(a *discord.AllowedMentions) {
	if a.Parse == nil {
		a.Parse = []discord.AllowedMentionType{}
	}
	if a.Roles == nil {
		a.Roles = []snowflake.ID{}
	}
	if a.Users == nil {
		a.Users = []snowflake.ID{}
	}
}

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

	if msg.Files != nil || len(msg.Components) > 0 || len(msg.Attachments) > 0 || msg.Poll != nil || msg.ThreadName != "" || len(msg.AppliedTags) > 0 || msg.Flags != 0 {
		add("only content, username, avatar_url, tts, embeds, and allowed_mentions are supported")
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
	if msg.AllowedMentions == nil {
		add("allowed_mentions.parse must be an array")
	} else {
		problems = append(problems, validateMentions(msg.AllowedMentions)...)
	}
	return problems
}

func validateEmbed(e *discord.Embed, i int, add func(string, ...any)) int {
	if e.Type != "" || e.Video != nil || e.Provider != nil || len(e.Components) > 0 || e.Flags != 0 {
		add("embeds[%d] uses a field this tool does not send", i)
	}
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
	if e.Color < 0 || e.Color > maxEmbedColor {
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

func embedHasBody(e *discord.Embed) bool {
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

func validateMentions(a *discord.AllowedMentions) []string {
	var problems []string
	add := func(format string, args ...any) {
		problems = append(problems, fmt.Sprintf(format, args...))
	}
	seen := map[discord.AllowedMentionType]bool{}
	for _, kind := range a.Parse {
		switch kind {
		case discord.AllowedMentionTypeUsers, discord.AllowedMentionTypeRoles, discord.AllowedMentionTypeEveryone:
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
	if seen[discord.AllowedMentionTypeUsers] && len(a.Users) > 0 {
		add("allowed_mentions lists %q in parse and also lists user ids", "users")
	}
	if seen[discord.AllowedMentionTypeRoles] && len(a.Roles) > 0 {
		add("allowed_mentions lists %q in parse and also lists role ids", "roles")
	}
	if len(a.Users) > maxMentionIDs {
		add("allowed_mentions.users has %d ids; limit is %d", len(a.Users), maxMentionIDs)
	}
	if len(a.Roles) > maxMentionIDs {
		add("allowed_mentions.roles has %d ids; limit is %d", len(a.Roles), maxMentionIDs)
	}
	return problems
}

func rejectUnknownJSON(data []byte) error {
	dec := json.NewDecoder(bytes.NewReader(data))
	var v any
	if err := dec.Decode(&v); err != nil {
		return fmt.Errorf("%w: %v", ErrInvalid, err)
	}
	if err := walkMessage(v); err != nil {
		return fmt.Errorf("%w: %v", ErrInvalid, err)
	}
	return nil
}

func walkMessage(v any) error {
	obj, ok := v.(map[string]any)
	if !ok {
		return fmt.Errorf("message must be a JSON object")
	}
	for key, value := range obj {
		switch key {
		case "content", "username", "avatar_url", "tts":
		case "embeds":
			if err := walkArray(value, "embeds", walkEmbed); err != nil {
				return err
			}
		case "allowed_mentions":
			if err := walkAllowedMentions(value); err != nil {
				return err
			}
		default:
			return fmt.Errorf("unknown field %q", key)
		}
	}
	return nil
}

func walkEmbed(v any) error {
	obj, ok := v.(map[string]any)
	if !ok {
		return fmt.Errorf("embed must be a JSON object")
	}
	for key, value := range obj {
		switch key {
		case "title", "description", "url", "timestamp", "color":
		case "footer":
			if err := walkObject(value, "footer", "text", "icon_url"); err != nil {
				return err
			}
		case "author":
			if err := walkObject(value, "author", "name", "url", "icon_url"); err != nil {
				return err
			}
		case "image", "thumbnail":
			if err := walkObject(value, key, "url"); err != nil {
				return err
			}
		case "fields":
			if err := walkArray(value, "fields", func(item any) error {
				return walkObject(item, "field", "name", "value", "inline")
			}); err != nil {
				return err
			}
		default:
			return fmt.Errorf("unknown field %q", key)
		}
	}
	return nil
}

func walkAllowedMentions(v any) error {
	if v == nil {
		return nil
	}
	return walkObject(v, "allowed_mentions", "parse", "roles", "users", "replied_user")
}

func walkArray(v any, name string, item func(any) error) error {
	if v == nil {
		return nil
	}
	arr, ok := v.([]any)
	if !ok {
		return fmt.Errorf("%s must be an array", name)
	}
	for _, el := range arr {
		if err := item(el); err != nil {
			return err
		}
	}
	return nil
}

func walkObject(v any, name string, keys ...string) error {
	if v == nil {
		return nil
	}
	obj, ok := v.(map[string]any)
	if !ok {
		return fmt.Errorf("%s must be a JSON object", name)
	}
	allowed := make(map[string]struct{}, len(keys))
	for _, key := range keys {
		allowed[key] = struct{}{}
	}
	for key := range obj {
		if _, ok := allowed[key]; !ok {
			return fmt.Errorf("unknown field %q", key)
		}
	}
	return nil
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
