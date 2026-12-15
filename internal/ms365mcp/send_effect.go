package ms365mcp

import (
	"encoding/json"
	"fmt"
	"net/mail"
	"strings"
)

type sendObject = map[string]json.RawMessage

func sendFields(raw json.RawMessage, allowed ...string) sendObject {
	var out sendObject
	if json.Unmarshal(raw, &out) != nil || out == nil {
		return nil
	}
	for name := range out {
		ok := false
		for _, key := range allowed {
			if key == name {
				ok = true
				break
			}
		}
		if !ok {
			return nil
		}
	}
	return out
}

func sendText(raw json.RawMessage) (string, bool) {
	if len(raw) == 0 || raw[0] != '"' {
		return "", false
	}
	var text string
	err := json.Unmarshal(raw, &text)
	return text, err == nil
}

func literalEmail(address string) bool {
	parsed, err := mail.ParseAddress(address)
	return err == nil && parsed.Name == "" && address == parsed.Address &&
		strings.Contains(address, "@") && !strings.ContainsAny(address, "\r\n\t ")
}

type sendFieldError struct{ field, reason string }

func (e sendFieldError) Error() string {
	return "Microsoft 365 could not approve " + e.field + ": " + e.reason + ". Nothing was sent."
}

func sendProblem(field, reason string) error {
	return sendFieldError{field, reason}
}

func addressFrom(raw json.RawMessage) string {
	addr := sendFields(raw, "address", "name")
	address, ok := sendText(addr["address"])
	if !ok || !literalEmail(address) {
		return ""
	}
	name, _ := sendText(addr["name"])
	if name == "" {
		return address
	}
	return inlineText(name) + " <" + address + ">"
}

func requestedFromMailbox(body json.RawMessage) string {
	var envelope, message sendObject
	if json.Unmarshal(body, &envelope) != nil || json.Unmarshal(envelope["Message"], &message) != nil {
		return ""
	}
	return addressFrom(sendFields(message["from"], "emailAddress")["emailAddress"])
}

func describeSend(tool string, args json.RawMessage) ([]string, string, error) {
	schema, ok := sendEffectSchemas[tool]
	if !ok {
		return nil, "", errSendNotReviewed
	}
	if err := schema.check(args, ""); err != nil {
		return nil, "", err
	}
	envelope := sendFields(args, "body", "confirm", "includeHeaders", "excludeResponse")
	body := sendFields(envelope["body"], schema.Properties["body"].keys()...)
	var recipients []string
	var content strings.Builder
	switch tool {
	case "send-mail":
		path := "body.Message"
		message := sendFields(body["Message"], schema.Properties["body"].Properties["Message"].keys()...)
		if err := renderSubject(&content, message, path); err != nil {
			return nil, "", err
		}
		if flag, _ := body["SaveToSentItems"]; string(flag) == "false" {
			content.WriteString("This message won’t be saved to Sent Items.\n")
		} else {
			content.WriteString("A copy will be saved to Sent Items.\n")
		}
		for _, group := range []struct{ field, label string }{{"toRecipients", "To"}, {"ccRecipients", "Cc"}, {"bccRecipients", "Bcc"}} {
			to, err := renderRecipients(message[group.field], group.label, path+"."+group.field, false, &content)
			if err != nil {
				return nil, "", err
			}
			recipients = append(recipients, to...)
		}
		if _, present := message["from"]; present && requestedFromMailbox(envelope["body"]) == "" {
			return nil, "", sendProblem(path+".from.emailAddress.address", "use a complete email address")
		}
		if err := renderAdvancedMessageProperties(&content, message, path, true); err != nil {
			return nil, "", err
		}
		if err := renderExtras(&content, message, path, "subject", "body", "toRecipients", "ccRecipients", "bccRecipients", "from",
			"singleValueExtendedProperties", "multiValueExtendedProperties", "internetMessageHeaders"); err != nil {
			return nil, "", err
		}
		if err := renderBody(&content, message["body"], path+".body"); err != nil {
			return nil, "", err
		}
	case "create-calendar-event":
		if err := renderSubject(&content, body, "body"); err != nil {
			return nil, "", err
		}
		for _, entry := range []struct{ key, title string }{{"start", "Starts"}, {"end", "Ends"}} {
			path := "body." + entry.key
			point := sendFields(body[entry.key], "dateTime", "timeZone")
			at, ok := sendText(point["dateTime"])
			if !ok || at == "" {
				return nil, "", sendProblem(path+".dateTime", "provide the local date and time")
			}
			zone, ok := sendText(point["timeZone"])
			if !ok || zone == "" {
				return nil, "", sendProblem(path+".timeZone", "provide the time zone")
			}
			fmt.Fprintf(&content, "%s: %s (%s)\n", entry.title, inlineText(at), inlineText(zone))
		}
		var err error
		recipients, err = renderRecipients(body["attendees"], "", "body.attendees", true, &content)
		if err != nil {
			return nil, "", err
		}
		if err := renderAdvancedMessageProperties(&content, body, "body", false); err != nil {
			return nil, "", err
		}
		if err := renderExtras(&content, body, "body", "subject", "body", "start", "end", "attendees",
			"singleValueExtendedProperties", "multiValueExtendedProperties"); err != nil {
			return nil, "", err
		}
		if err := renderBody(&content, body["body"], "body.body"); err != nil {
			return nil, "", err
		}
	}
	if len(recipients) == 0 {
		if tool == "send-mail" {
			return nil, "", sendProblem("body.Message.toRecipients/ccRecipients/bccRecipients", "name at least one recipient by email address")
		}
		return nil, "", sendProblem("body.attendees", "name at least one attendee by email address")
	}
	return recipients, strings.TrimSuffix(content.String(), "\n"), nil
}

// Keep appointment-only creation on the existing path. Treat malformed input
// and alternate or flattened fields as unknown, never proof of no attendees.
func couldInvite(args json.RawMessage) bool {
	req := sendFields(args, "body", "confirm", "includeHeaders", "excludeResponse")
	var body sendObject
	if req == nil || json.Unmarshal(req["body"], &body) != nil || body == nil {
		return true
	}
	for key, raw := range body {
		if !strings.EqualFold(key, "attendees") {
			continue
		}
		var entries []json.RawMessage
		if key != "attendees" || json.Unmarshal(raw, &entries) != nil || entries == nil || len(entries) != 0 {
			return true
		}
	}
	return false
}
