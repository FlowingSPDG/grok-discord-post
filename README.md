# grok-discord-post

Small static Go CLI that posts one message to a Discord incoming webhook.
The JSON is typed, checked against Discord's limits, and only then sent.
Call this binary from a scheduled routine instead of hand-building the HTTP request.

## Build

Go 1.27.4. The Discord payload types and HTTP client come from [disgo](https://github.com/disgoorg/disgo) v0.20.0. See [Library](#library).

```bash
CGO_ENABLED=0 go build -trimpath -ldflags "-s -w" -o discord-post ./cmd/discord-post
```

`CGO_ENABLED=0` produces one static binary.

## Usage

The webhook URL comes only from the environment. It is not a flag or argument, and errors never print it.

```bash
export DISCORD_WEBHOOK_URL='https://discord.com/api/webhooks/ID/TOKEN'

discord-post --content '本日の処理が完了しました。'
discord-post --file message.json
discord-post < message.json
discord-post --dry-run --file message.json
```

`--file` and `--content` cannot be combined. With neither flag, JSON is read from stdin. `--file -` is also stdin.

`--dry-run` validates and prints the normalized payload. It does not send. `DISCORD_WEBHOOK_URL` is optional for a dry run, but if it is set it must still be a Discord webhook URL. An optional `thread_id` query parameter on that URL is kept, for forum channels. `wait` is set by the tool.

## Example

```json
{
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
}
```

If `allowed_mentions` is omitted, it is sent as `{"parse":[],"roles":[],"users":[],"replied_user":false}`. `parse` is empty, so nothing is pinged unless the message explicitly allows it. Webhooks otherwise parse user mentions by default; this tool does not. The extra keys are disgo's struct, which always encodes them.

To notify one role and nobody else:

```json
{"content":"<@&123456789012345678>","allowed_mentions":{"parse":[],"roles":["123456789012345678"]}}
```

Accepted fields are `content`, `username`, `avatar_url`, `tts`, `embeds` (`title`, `description`, `url`, `color`, `timestamp`, `footer`, `author`, `fields`, `image`, `thumbnail`), and `allowed_mentions` (`parse`, `roles`, `users`, `replied_user`). Any other field is rejected. Files, polls, and components are out of scope.

## Limits

Counts are Unicode code points, not bytes, so Japanese text is one character per code point. For embed text, leading and trailing whitespace is excluded, matching Discord's embed limits. Content length includes every code point.

- `content`: 2000
- embeds: at most 10
- title 256, description 4096, fields 25, field name 256, field value 1024
- footer text 2048, author name 256
- those text fields, summed across every embed: 6000
- username, when set: 1–80 characters, no control characters, and it must not contain `clyde` or `discord`
- at least one of `content` or `embeds`
- `allowed_mentions.users` and `.roles`: at most 100 snowflakes each
- a mention type in `parse` cannot also list ids (`users` with `users`, or `roles` with `roles`)

`color` is a decimal integer from 0 through 16777215. `timestamp` is RFC3339.

## Sending

disgo posts the message with `?wait=true`, so success means Discord accepted it. Each request times out after 30 seconds. Redirects are not followed.

HTTP 429 is retried by disgo, at most 3 attempts, using Discord's rate-limit headers (`Retry-After` is read as whole seconds). HTTP 5xx and network errors are not retried by disgo; this tool retries them 3 times, waiting 200ms, then 400ms, then 800ms. Other 4xx responses are not retried.

A timeout can happen after Discord has already stored the message. A later retry can post a duplicate.

On success the process prints `posted <message id>`.

## Library

Execute Webhook types and the HTTP call go through disgo's webhook client (`discord.WebhookMessageCreate`, `webhook.New`). This tool still checks limits before that call, forces `allowed_mentions.parse` to `[]` when the field is omitted, reads the URL only from the environment, redacts it, and implements `--dry-run` and the exit codes.

Checked on 2026-11-29:

| Package | Stars | License | Open issues | Last commit | Last release |
| --- | ---: | --- | ---: | --- | --- |
| [disgoorg/disgo](https://github.com/disgoorg/disgo) | 633 | Apache-2.0 | 19 | 2026-11-24 | v0.20.0 on 2026-11-06 |
| [bwmarrin/discordgo](https://github.com/bwmarrin/discordgo) | 5997 | BSD-3-Clause | 234 | 2026-02-14 | v0.29.0 on 2025-05-24 |
| [gtuk/discordwebhook](https://github.com/gtuk/discordwebhook) | 47 | none | 5 | 2023-06-08 | v1.2.0 on 2023-11-08 |
| [typical-developers/discord-webhooks-go](https://github.com/typical-developers/discord-webhooks-go) | 4 | GPL-3.0 | 0 | — | — |

disgo is the one that is both current and a fit: a dedicated webhook client, embeds, `allowed_mentions` (including a default), and a rate limiter. The maintainers shipped v0.20.0 this month and were still committing on 24 November. Nineteen open issues is a manageable queue.

discordgo is the popular full client and its license is fine, but v0.29.0 is from May 2025 and the last commit is February 2026, with 234 open issues. It also pulls in gateway and voice code this tool does not need. gtuk/discordwebhook has no license and has not been updated since 2023. discord-webhooks-go is GPL-3.0 and has 4 stars.

## Exit codes

| Code | Meaning |
| ---: | --- |
| 0 | The message was sent, or a dry run passed validation |
| 1 | Invalid input, or the message failed validation |
| 2 | `DISCORD_WEBHOOK_URL` is missing or is not an `https` `discord.com` / `discordapp.com` webhook URL |
| 3 | Discord rejected the message (HTTP 4xx other than 429) |
| 4 | Network error, HTTP 5xx, or a rate limit that did not clear within the retries |

## CI

GitHub Actions runs `go vet`, `go test ./...`, and a `CGO_ENABLED=0` build. A `v*` tag publishes linux/amd64, linux/arm64, darwin (amd64 and arm64), and windows (amd64 and arm64) binaries. No credentials are stored in the repo.
