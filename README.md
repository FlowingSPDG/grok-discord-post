# grok-discord-post

Small static Go CLI that posts one message to a Discord incoming webhook.
The JSON is typed, checked against Discord's limits, and only then sent.
Call this binary from a scheduled routine instead of hand-building the HTTP request.

## Build

Go 1.27.4. Standard library only.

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

If `allowed_mentions` is omitted, the payload is sent as `{"parse":[]}`. Nothing is pinged unless the message explicitly allows it. Webhooks otherwise parse user mentions by default; this tool does not.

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

The POST uses `?wait=true`, so success means Discord accepted the message. Each attempt times out after 30 seconds. Redirects are not followed.

HTTP 429 waits for `retry_after` (seconds, from the JSON body, otherwise `Retry-After` or `X-RateLimit-Reset-After`). It retries at most 3 times and stops if the delay is over 30 seconds. A `retry_after` of 0 waits 250ms. HTTP 5xx and network errors retry 3 times, waiting 200ms, then 400ms, then 800ms. Other 4xx responses are not retried.

A timeout can happen after Discord has already stored the message. A later retry can post a duplicate.

On success the process prints `posted <message id>`.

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
