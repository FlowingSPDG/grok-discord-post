package webhook

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestJapaneseContentLimit(t *testing.T) {
	ok := strings.Repeat("あ", maxContent)
	if len(ok) <= maxContent {
		t.Fatal("setup: あ must be more than one byte, or the test does not prove rune counting")
	}
	if err := prepareContent(t, ok); err != nil {
		t.Fatal(err)
	}

	bad := strings.Repeat("あ", maxContent+1)
	err := prepareContent(t, bad)
	want := "invalid message: content is 2001 characters; limit is 2000"
	if err == nil || err.Error() != want {
		t.Fatalf("got %v", err)
	}

	// One emoji outside the BMP is one code point, not two UTF-16 units and not four bytes.
	if err := prepareContent(t, strings.Repeat("😀", maxContent)); err != nil {
		t.Fatal(err)
	}
	if runeLen("😀") != 1 {
		t.Fatalf("emoji chars = %d", runeLen("😀"))
	}
}

func TestContentCountsSurroundingSpaces(t *testing.T) {
	// Content length includes surrounding whitespace. Discord documents the
	// trim rule for embed fields, not for content.
	padded := " " + strings.Repeat("a", maxContent) + " "
	err := prepareContent(t, padded)
	if err == nil || err.Error() != "invalid message: content is 2002 characters; limit is 2000" {
		t.Fatalf("got %v", err)
	}
	if err := Prepare(&Message{Content: " \n\t "}); err == nil || err.Error() != "invalid message: message needs content or at least one embed" {
		t.Fatalf("got %v", err)
	}

	title := " " + strings.Repeat("a", maxEmbedTitle) + " "
	if err := Prepare(&Message{Embeds: []Embed{{Title: title}}}); err != nil {
		t.Fatal(err)
	}
	over := " " + strings.Repeat("題", maxEmbedTitle+1) + " "
	err = Prepare(&Message{Embeds: []Embed{{Title: over}}})
	if err == nil || err.Error() != "invalid message: embeds[0].title is 257 characters; limit is 256" {
		t.Fatalf("got %v", err)
	}
}

func TestEmbedCharacterLimits(t *testing.T) {
	title := strings.Repeat("題", maxEmbedTitle)
	if len(title) == embedLen(title) {
		t.Fatal("setup: expected multi-byte title")
	}
	msg := &Message{Embeds: []Embed{{
		Title:       title,
		Description: strings.Repeat("文", maxEmbedDescription),
		Author:      &EmbedAuthor{Name: strings.Repeat("名", maxAuthorName)},
		Footer:      &EmbedFooter{Text: strings.Repeat("脚", maxFooterText)},
		Fields: []EmbedField{{
			Name:  strings.Repeat("項", maxFieldName),
			Value: strings.Repeat("値", maxFieldValue),
		}},
	}}}
	// Individual fields are at their limits, but the sum is far over 6000.
	err := Prepare(msg)
	if err == nil || !strings.Contains(err.Error(), "embed text is") {
		t.Fatalf("got %v", err)
	}

	msg = &Message{Embeds: []Embed{
		{Description: strings.Repeat("a", maxEmbedDescription)},
		{Description: strings.Repeat("b", maxEmbedText-maxEmbedDescription)},
	}}
	if err := Prepare(msg); err != nil {
		t.Fatal(err)
	}
	msg.Embeds[1].Description = strings.Repeat("b", maxEmbedText-maxEmbedDescription+1)
	err = Prepare(msg)
	want := "invalid message: embed text is 6001 characters; limit is 6000 across all embeds"
	if err == nil || err.Error() != want {
		t.Fatalf("got %v", err)
	}

	cases := []struct {
		name string
		msg  *Message
		want string
	}{
		{
			name: "title",
			msg:  &Message{Embeds: []Embed{{Title: strings.Repeat("題", maxEmbedTitle+1)}}},
			want: "invalid message: embeds[0].title is 257 characters; limit is 256",
		},
		{
			name: "description",
			msg:  &Message{Embeds: []Embed{{Description: strings.Repeat("a", maxEmbedDescription+1)}}},
			want: "invalid message: embeds[0].description is 4097 characters; limit is 4096",
		},
		{
			name: "author",
			msg:  &Message{Embeds: []Embed{{Author: &EmbedAuthor{Name: strings.Repeat("名", maxAuthorName+1)}}}},
			want: "invalid message: embeds[0].author.name is 257 characters; limit is 256",
		},
		{
			name: "footer",
			msg:  &Message{Embeds: []Embed{{Footer: &EmbedFooter{Text: strings.Repeat("a", maxFooterText+1)}}}},
			want: "invalid message: embeds[0].footer.text is 2049 characters; limit is 2048",
		},
		{
			name: "field name",
			msg:  &Message{Embeds: []Embed{{Fields: []EmbedField{{Name: strings.Repeat("項", maxFieldName+1), Value: "v"}}}}},
			want: "invalid message: embeds[0].fields[0].name is 257 characters; limit is 256",
		},
		{
			name: "field value",
			msg:  &Message{Embeds: []Embed{{Fields: []EmbedField{{Name: "n", Value: strings.Repeat("値", maxFieldValue+1)}}}}},
			want: "invalid message: embeds[0].fields[0].value is 1025 characters; limit is 1024",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := Prepare(tc.msg)
			if err == nil || err.Error() != tc.want {
				t.Fatalf("got %v", err)
			}
		})
	}
}

func TestEmbedStructure(t *testing.T) {
	fields := make([]EmbedField, maxEmbedFields)
	for i := range fields {
		fields[i] = EmbedField{Name: "n", Value: "v", Inline: true}
	}
	if err := Prepare(&Message{Embeds: []Embed{{Fields: fields}}}); err != nil {
		t.Fatal(err)
	}
	fields = append(fields, EmbedField{Name: "n", Value: "v"})
	err := Prepare(&Message{Embeds: []Embed{{Fields: fields}}})
	if err == nil || err.Error() != "invalid message: embeds[0] has 26 fields; limit is 25" {
		t.Fatalf("got %v", err)
	}

	if err := Prepare(&Message{}); err == nil || err.Error() != "invalid message: message needs content or at least one embed" {
		t.Fatalf("empty: %v", err)
	}
	if err := Prepare(&Message{Embeds: []Embed{{}}}); err == nil || err.Error() != "invalid message: embeds[0] is empty" {
		t.Fatalf("empty embed: %v", err)
	}
	if err := Prepare(&Message{Embeds: []Embed{{Image: &EmbedMedia{URL: "https://example.com/a.png"}}}}); err != nil {
		t.Fatal(err)
	}
	if err := Prepare(&Message{Embeds: []Embed{{Thumbnail: &EmbedMedia{URL: "attachment://shot.png"}}}}); err != nil {
		t.Fatal(err)
	}

	color := maxEmbedColor
	if err := Prepare(&Message{Embeds: []Embed{{Title: "t", Color: &color, Timestamp: "2026-11-29T00:00:00Z"}}}); err != nil {
		t.Fatal(err)
	}
	if err := Prepare(&Message{Embeds: []Embed{{Title: "t", Timestamp: "2026-11-29T00:00:00.5+09:00"}}}); err != nil {
		t.Fatal(err)
	}
	badColor := maxEmbedColor + 1
	err = Prepare(&Message{Embeds: []Embed{{Title: "t", Color: &badColor}}})
	if err == nil || err.Error() != "invalid message: embeds[0].color must be between 0 and 16777215" {
		t.Fatalf("color: %v", err)
	}
	negative := -1
	err = Prepare(&Message{Embeds: []Embed{{Title: "t", Color: &negative}}})
	if err == nil || !strings.Contains(err.Error(), "color must be between 0 and 16777215") {
		t.Fatalf("negative color: %v", err)
	}
	err = Prepare(&Message{Embeds: []Embed{{Title: "t", Timestamp: "2026-11-29"}}})
	if err == nil || err.Error() != "invalid message: embeds[0].timestamp must be RFC3339" {
		t.Fatalf("timestamp: %v", err)
	}
	err = Prepare(&Message{Embeds: []Embed{{Title: "t", URL: "javascript:alert(1)"}}})
	if err == nil || err.Error() != "invalid message: embeds[0].url must be an http(s) URL" {
		t.Fatalf("url: %v", err)
	}
	err = Prepare(&Message{Embeds: []Embed{{Image: &EmbedMedia{URL: ""}}}})
	if err == nil || !strings.Contains(err.Error(), "embeds[0].image.url is empty") {
		t.Fatalf("image: %v", err)
	}
	err = Prepare(&Message{Embeds: []Embed{{Footer: &EmbedFooter{}}}})
	if err == nil || !strings.Contains(err.Error(), "embeds[0].footer.text is empty") {
		t.Fatalf("footer: %v", err)
	}
	err = Prepare(&Message{Embeds: []Embed{{Author: &EmbedAuthor{IconURL: "https://example.com/a.png"}}}})
	if err == nil || !strings.Contains(err.Error(), "embeds[0].author.name is empty") {
		t.Fatalf("author: %v", err)
	}
	err = Prepare(&Message{Embeds: []Embed{{Fields: []EmbedField{{Name: " ", Value: " "}}}}})
	if err == nil || !strings.Contains(err.Error(), "fields[0].name is empty") || !strings.Contains(err.Error(), "fields[0].value is empty") {
		t.Fatalf("blank field: %v", err)
	}

	tooMany := make([]Embed, maxEmbeds+1)
	for i := range tooMany {
		tooMany[i] = Embed{Title: "t"}
	}
	err = Prepare(&Message{Embeds: tooMany})
	if err == nil || !strings.Contains(err.Error(), "embeds has 11 items; limit is 10") {
		t.Fatalf("count: %v", err)
	}
}

func TestUsernameAndMentions(t *testing.T) {
	if err := Prepare(&Message{Content: "x", Username: strings.Repeat("名", maxUsername)}); err != nil {
		t.Fatal(err)
	}
	err := Prepare(&Message{Content: "x", Username: strings.Repeat("名", maxUsername+1)})
	if err == nil || err.Error() != "invalid message: username is 81 characters; limit is 80" {
		t.Fatalf("username length: %v", err)
	}
	for _, name := range []string{"discord", "My Discord Bot", "clyde", "CLYDE-alerts"} {
		err := Prepare(&Message{Content: "x", Username: name})
		if err == nil || !strings.Contains(err.Error(), "username must not contain") {
			t.Fatalf("%q: %v", name, err)
		}
	}
	err = Prepare(&Message{Content: "x", Username: "bad\nname"})
	if err == nil || !strings.Contains(err.Error(), "control character") {
		t.Fatalf("control: %v", err)
	}
	err = Prepare(&Message{Content: "x", AvatarURL: "not a url"})
	if err == nil || err.Error() != "invalid message: avatar_url must be an http(s) URL" {
		t.Fatalf("avatar: %v", err)
	}

	if err := Prepare(&Message{Content: "hi", AllowedMentions: &AllowedMentions{Parse: []string{"users"}}}); err != nil {
		t.Fatal(err)
	}
	if err := Prepare(&Message{
		Content:         "@everyone",
		AllowedMentions: &AllowedMentions{Parse: []string{"everyone"}, Users: []string{"123"}},
	}); err != nil {
		t.Fatal(err)
	}
	if err := Prepare(&Message{
		Content:         "<@&123>",
		AllowedMentions: &AllowedMentions{Parse: []string{}, Roles: []string{"123"}},
	}); err != nil {
		t.Fatal(err)
	}

	err = Prepare(&Message{
		Content:         "x",
		AllowedMentions: &AllowedMentions{Parse: []string{"users"}, Users: []string{"123"}},
	})
	if err == nil || err.Error() != `invalid message: allowed_mentions lists "users" in parse and also lists user ids` {
		t.Fatalf("users exclusive: %v", err)
	}
	err = Prepare(&Message{
		Content:         "x",
		AllowedMentions: &AllowedMentions{Parse: []string{"roles"}, Roles: []string{"123"}},
	})
	if err == nil || !strings.Contains(err.Error(), `lists "roles" in parse`) {
		t.Fatalf("roles exclusive: %v", err)
	}
	err = Prepare(&Message{Content: "x", AllowedMentions: &AllowedMentions{Parse: []string{"bots"}}})
	if err == nil || err.Error() != `invalid message: allowed_mentions.parse contains unknown type "bots"` {
		t.Fatalf("unknown parse: %v", err)
	}
	err = Prepare(&Message{Content: "x", AllowedMentions: &AllowedMentions{Parse: []string{"users", "users"}}})
	if err == nil || !strings.Contains(err.Error(), `lists "users" more than once`) {
		t.Fatalf("dup: %v", err)
	}
	ids := make([]string, maxMentionIDs+1)
	for i := range ids {
		ids[i] = "123456789012345678"
	}
	err = Prepare(&Message{Content: "x", AllowedMentions: &AllowedMentions{Parse: []string{}, Users: ids}})
	if err == nil || err.Error() != "invalid message: allowed_mentions.users has 101 ids; limit is 100" {
		t.Fatalf("id cap: %v", err)
	}
	err = Prepare(&Message{Content: "x", AllowedMentions: &AllowedMentions{Parse: []string{}, Roles: []string{"nope"}}})
	if err == nil || err.Error() != "invalid message: allowed_mentions.roles[0] is not a snowflake" {
		t.Fatalf("snowflake: %v", err)
	}
}

func TestParseRejectsUnknownAndTrailingJSON(t *testing.T) {
	cases := []string{
		`{"content":"hi","flags":4}`,
		`{"content":"hi","embeds":[{"title":"t","type":"rich"}]}`,
		`{"content":"hi","embeds":[{"title":"t","image":{"url":"https://example.com/a.png","proxy_url":"https://cdn.example/a.png"}}]}`,
		`{"content":"hi"}{"content":"again"}`,
		`{"content":"hi"} trailing`,
	}
	for _, in := range cases {
		_, err := Parse(strings.NewReader(in))
		if err == nil {
			t.Fatalf("accepted %s", in)
		}
		if !strings.Contains(err.Error(), "invalid message") {
			t.Fatalf("%s: %v", in, err)
		}
	}
	if _, err := Parse(strings.NewReader(`{"content":"hi","flags":4}`)); err == nil || !strings.Contains(err.Error(), `unknown field "flags"`) {
		t.Fatal(err)
	}
}

func TestMarshalNormalizedPayload(t *testing.T) {
	raw := `{
		"content": "こんにちは",
		"username": " 日次 ",
		"avatar_url": "https://cdn.example.com/a.png?q=1&r=2",
		"tts": false,
		"embeds": [{"title": "題", "color": 0, "image": {"url": " attachment://shot.png "}}]
	}`
	msg, err := Parse(strings.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	if err := Prepare(msg); err != nil {
		t.Fatal(err)
	}
	got, err := Marshal(msg, true)
	if err != nil {
		t.Fatal(err)
	}
	want := `{
  "content": "こんにちは",
  "username": "日次",
  "avatar_url": "https://cdn.example.com/a.png?q=1&r=2",
  "embeds": [
    {
      "title": "題",
      "color": 0,
      "image": {
        "url": "attachment://shot.png"
      }
    }
  ],
  "allowed_mentions": {
    "parse": []
  }
}
`
	if string(got) != want {
		t.Fatalf("payload:\n%s", got)
	}
	if strings.Contains(string(got), `\u003c`) || strings.Contains(string(got), `\u0026`) {
		t.Fatalf("HTML escaped: %s", got)
	}

	explicit, err := Parse(strings.NewReader(`{"content":"@everyone","tts":true,"allowed_mentions":{"parse":["everyone"],"replied_user":true}}`))
	if err != nil {
		t.Fatal(err)
	}
	if err := Prepare(explicit); err != nil {
		t.Fatal(err)
	}
	encoded, err := Marshal(explicit, false)
	if err != nil {
		t.Fatal(err)
	}
	var decoded map[string]any
	if err := json.Unmarshal(encoded, &decoded); err != nil {
		t.Fatal(err)
	}
	if decoded["tts"] != true {
		t.Fatalf("tts: %#v", decoded["tts"])
	}
	mentions := decoded["allowed_mentions"].(map[string]any)
	parse := mentions["parse"].([]any)
	if len(parse) != 1 || parse[0] != "everyone" {
		t.Fatalf("parse: %#v", mentions)
	}
	if mentions["replied_user"] != true {
		t.Fatalf("replied_user: %#v", mentions["replied_user"])
	}
}

func TestExampleMessage(t *testing.T) {
	const example = `{
  "username": "日次レポート",
  "content": "本日の稼働は正常です。",
  "embeds": [
    {
      "title": "日次サマリ",
      "description": "エラーはありません。",
      "url": "https://example.com/status",
      "color": 5763719,
      "timestamp": "2026-11-29T00:00:00Z",
      "author": {"name": "ops", "url": "https://example.com"},
      "footer": {"text": "自動投稿", "icon_url": "https://example.com/icon.png"},
      "image": {"url": "https://example.com/plot.png"},
      "thumbnail": {"url": "attachment://thumb.png"},
      "fields": [
        {"name": "状態", "value": "OK", "inline": true}
      ]
    }
  ]
}`
	msg, err := Parse(strings.NewReader(example))
	if err != nil {
		t.Fatal(err)
	}
	if err := Prepare(msg); err != nil {
		t.Fatal(err)
	}
	encoded, err := Marshal(msg, false)
	if err != nil {
		t.Fatal(err)
	}
	var out struct {
		AllowedMentions struct {
			Parse []string `json:"parse"`
		} `json:"allowed_mentions"`
	}
	if err := json.Unmarshal(encoded, &out); err != nil {
		t.Fatal(err)
	}
	if out.AllowedMentions.Parse == nil || len(out.AllowedMentions.Parse) != 0 {
		t.Fatalf("parse = %#v", out.AllowedMentions.Parse)
	}
}

func prepareContent(t *testing.T, content string) error {
	t.Helper()
	msg, err := Parse(strings.NewReader(jsonString("content", content)))
	if err != nil {
		t.Fatal(err)
	}
	return Prepare(msg)
}

func jsonString(key, value string) string {
	b, err := json.Marshal(map[string]string{key: value})
	if err != nil {
		panic(err)
	}
	return string(b)
}
