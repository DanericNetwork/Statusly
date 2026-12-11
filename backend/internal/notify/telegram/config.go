package telegram

import (
	"encoding/json"
	"regexp"
	"strings"

	"github.com/DanericNetwork/statusly/backend/internal/check"
)

// Config is a Telegram channel's config. bot_token and chat_id are
// required.
type Config struct {
	// BotToken is the token @BotFather gave the bot, such as
	// "123456789:AAH…". It lets anyone act as the bot, so it is a secret:
	// stored encrypted, never returned.
	BotToken string `json:"bot_token"`
	// ChatID is the chat the messages go to: its numeric ID (a group's is
	// negative) or a public channel's @username.
	ChatID string `json:"chat_id"`
	// MessageThreadID is the topic of a forum group the messages go to.
	MessageThreadID *int64 `json:"message_thread_id"`
	// Silent sends the messages without a sound.
	Silent bool `json:"silent"`
}

var (
	// token is a bot token: the bot's id, a colon and a secret part. The
	// check also keeps the token from changing the path of the API URL it
	// goes into.
	token = regexp.MustCompile(`^[0-9]{1,20}:[A-Za-z0-9_-]{20,100}$`)
	// chatID is a chat's numeric ID, or a public channel's or group's
	// @username (5 to 32 letters, digits and underscores).
	chatID = regexp.MustCompile(`^(-?[0-9]{1,20}|@[A-Za-z][A-Za-z0-9_]{4,31})$`)
)

// parse decodes and checks a config. A problem with one setting is a
// check.FieldErrors. The messages never repeat the token.
func parse(raw json.RawMessage) (Config, error) {
	var c Config
	if err := check.Decode(raw, &c); err != nil {
		return c, err
	}
	fields := check.FieldErrors{}
	switch {
	case strings.TrimSpace(c.BotToken) == "":
		fields["bot_token"] = "Enter the bot token."
	case !token.MatchString(c.BotToken):
		fields["bot_token"] = "Enter the token @BotFather gave the bot, such as 123456789:AAH…"
	}
	switch {
	case strings.TrimSpace(c.ChatID) == "":
		fields["chat_id"] = "Enter the chat ID."
	case !chatID.MatchString(c.ChatID):
		fields["chat_id"] = "Enter a chat ID, such as -1001234567890, or a channel's @username."
	}
	if c.MessageThreadID != nil && *c.MessageThreadID < 1 {
		fields["message_thread_id"] = "Enter the topic's ID: a whole number from 1."
	}
	if len(fields) > 0 {
		return c, fields
	}
	return c, nil
}
