package discord

import (
	"errors"
	"fmt"
	"log/slog"
	"regexp"
	"strings"
	"sync"

	"github.com/bwmarrin/discordgo"
)

// discordgo reports why a socket closed (for example "websocket: close 4014:
// Disallowed intent(s)") only through its package logger. This routes that
// logger into slog and keeps the newest warning or error so the disconnect
// handler can carry the cause. Debug-level discordgo output is dropped because
// it includes the identify packet, which holds the bot token.
var lastDriverCause struct {
	mu   sync.Mutex
	text string
}

func init() {
	discordgo.Logger = func(level, _ int, format string, args ...interface{}) {
		if level >= discordgo.LogDebug {
			return
		}
		text := fmt.Sprintf(format, args...)
		if len(text) > 300 {
			text = text[:300]
		}
		switch {
		case level <= discordgo.LogError:
			slog.Warn("discord driver", "module", "discord", "message", text)
		case level == discordgo.LogWarning:
			slog.Info("discord driver", "module", "discord", "message", text)
		default:
			slog.Debug("discord driver", "module", "discord", "message", text)
		}
		if level <= discordgo.LogWarning {
			lastDriverCause.mu.Lock()
			lastDriverCause.text = text
			lastDriverCause.mu.Unlock()
		}
	}
}

func driverCause() string {
	lastDriverCause.mu.Lock()
	defer lastDriverCause.mu.Unlock()
	return lastDriverCause.text
}

var fatalClose = regexp.MustCompile(`close (4004|4010|4011|4012|4013|4014)\b`)

// IsFatalGatewayClose reports a close code that retrying cannot fix: bad
// token, invalid shard or API version, or intents the bot may not use.
func IsFatalGatewayClose(err error) bool {
	return err != nil && fatalClose.MatchString(err.Error())
}

// onDisconnect handles a socket that closed while the gateway was meant to be
// open. discordgo's own reconnect loop is disabled (it retries forever and
// re-identifies each time), so the loss goes to the host, which decides whether
// and when to reconnect.
func (g *Gateway) onDisconnect() {
	g.mu.Lock()
	wasOpen := g.opened
	g.opened, g.ready = false, false
	g.mu.Unlock()
	if !wasOpen {
		return
	}
	cause := strings.TrimSpace(driverCause())
	if cause == "" {
		cause = "the gateway socket closed without a reported reason"
	}
	err := errors.New(cause)
	slog.Info("discord gateway connection lost", "module", "discord", "receipt", true,
		"integration_id", g.config.Destination.IntegrationID, "cause", cause, "fatal", IsFatalGatewayClose(err))
	if g.config.OnLost != nil {
		g.config.OnLost(err)
		return
	}
	g.fail(err)
}
