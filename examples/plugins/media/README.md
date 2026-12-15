# Run Telegram, echo and the media example together

[简体中文](README.zh-CN.md)

Send plain text or images in chats with two test Bots; echo returns them in order. Send `/media` to upload the bundled PNG, send an album of two images, and send text with a button. Clicking the button edits that text.

## Telegram configuration

See the [development guide](../../../docs/agent/development/local-run.md#开发运行与热部署) for local development and hot reload.

Create a new data directory at the repository root and save the following as `<data_dir>/core_config.json`. The configuration key `telegram` is the platform ID; `package` is the component ID:

```json
{
  "adapters": {
    "telegram": {
      "package": "alonabot-adapter-telegram",
      "default_instance": "tg_a",
      "instances": {
        "tg_a": {
          "token": "${TELEGRAM_BOT_TOKEN_A}",
          "api_base_url": "https://api.telegram.org",
          "proxy_mode": "none"
        },
        "tg_b": {
          "token": "${TELEGRAM_BOT_TOKEN_B}",
          "api_base_url": "https://api.telegram.org",
          "proxy_mode": "none"
        }
      }
    }
  }
}
```

## Start Core

Export `TELEGRAM_BOT_TOKEN_A` and `TELEGRAM_BOT_TOKEN_B` in the current shell using two different Bots. Core preserves the placeholders in the file and passes an expanded runtime copy to the Telegram Adapter. Then run from the repository root:

```fish
git clone https://github.com/AlonaBot/alonabot-adapter-telegram.git ../alonabot-adapter-telegram
go run ./cmd/alonabot run ../alonabot-adapter-telegram examples/plugins/echo examples/plugins/media --data-dir <data_dir>
```

Append `--stdio` to switch process transport, or `--reload` to watch source and configuration. Replies follow the user's locale, falling back to the Core default.

## Images and edit buttons

echo returns the Incoming source of inbound images directly; sending within the same instance reuses the platform file_id. media sends text after the album and attaches the button to that text.

The example saves the last handle from `result.Refs()` only after a successful send whose trailing text has a usable message ID. Partial failures preserve content already sent by the platform and return an error.

The edit button is a one-shot demonstration. Its pending handle is stored in the plugin's managed SQLite and deleted after a successful edit.

## Struct arguments and subplugins

Send `/caption a  custom caption` to receive the example image with that exact caption. `Caption.Text` uses `arg:"text,raw"` to preserve internal whitespace. Returning `(message.Content, error)` from the Handler sends it automatically.

It belongs to `p.Sub("captions")`, requires `permission.User` by default, and has command path `/caption` and route_id `cmd.caption`.

## Check and build

Check and build from the repository root:

```fish
go run ./cmd/alonabot check examples/plugins/media
go run ./cmd/alonabot build examples/plugins/media --out /tmp/alonabot-media
```

`New()` only registers behavior, with every registration explicit. The original `/media` uses `c.Send` for the full `SendResult`, saves the editable text handle, then handles button clicks. `/caption` demonstrates struct arguments and subplugins without retaining send receipts.

English and Chinese button labels and prompts come from i18n resources.

## Render a text card

Configure the [Core rendering service](../../../docs/reference/management/access/settings.md#渲染服务设置) and send `/render Hello`. The plugin escapes the text with `html/template`, sends the styles and image from `embed.FS`, and replies with the rendered card.

If the service is not configured or the token is wrong, the command asks you to check the Core settings.
