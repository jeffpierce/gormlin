package discord

import (
	"errors"
	"github.com/bwmarrin/discordgo"
	"net/http"
)

// Only protocol-confirmed authentication/configuration failures suppress retries.
// Dial, lookup, timeout and unclassified errors retain paced recovery.
func permanentOpenFailure(err error) bool {
	if IsFatalGatewayClose(err) {
		return true
	}
	var rest *discordgo.RESTError
	return errors.As(err, &rest) && rest.Response != nil &&
		(rest.Response.StatusCode == http.StatusUnauthorized || rest.Response.StatusCode == http.StatusForbidden)
}
