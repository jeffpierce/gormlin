package ms365mcp

import (
	"bytes"
	"encoding/json"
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

func addressFrom(raw json.RawMessage) string {
	addr := sendFields(raw, "address", "name")
	address, ok := sendText(addr["address"])
	if !ok || !literalEmail(address) {
		return ""
	}
	if rawName, present := addr["name"]; present {
		if _, ok := sendText(rawName); !ok {
			return ""
		}
	}
	return address
}

func validContent(raw json.RawMessage) bool {
	obj := sendFields(raw, "contentType", "content")
	format, ok := sendText(obj["contentType"])
	_, content := sendText(obj["content"])
	// Text is fully visible without trusting rendering HTML.
	return ok && content && format == "text"
}

func describeSend(tool string, args json.RawMessage) ([]string, string, error) {
	envelope := sendFields(args, "body", "confirm")
	if raw, ok := envelope["confirm"]; ok && string(raw) != "true" && string(raw) != "false" {
		return nil, "", errSendDetails
	}
	var recipients []string
	switch tool {
	case "send-mail":
		req := sendFields(envelope["body"], "Message", "SaveToSentItems")
		msg := sendFields(req["Message"], "subject", "body", "toRecipients", "ccRecipients", "bccRecipients")
		if _, ok := sendText(msg["subject"]); !ok || !validContent(msg["body"]) {
			return nil, "", errSendDetails
		}
		if flag, ok := req["SaveToSentItems"]; ok && string(flag) != "true" && string(flag) != "false" {
			return nil, "", errSendDetails
		}
		for _, group := range []struct{ field, label string }{{"toRecipients", "To"}, {"ccRecipients", "Cc"}, {"bccRecipients", "Bcc"}} {
			raw, ok := msg[group.field]
			if !ok {
				continue
			}
			var entries []json.RawMessage
			if json.Unmarshal(raw, &entries) != nil || entries == nil {
				return nil, "", errSendDetails
			}
			for _, entry := range entries {
				address := addressFrom(sendFields(entry, "emailAddress")["emailAddress"])
				if address == "" {
					return nil, "", errSendDetails
				}
				recipients = append(recipients, group.label+": "+address)
			}
		}
	case "create-calendar-event":
		event := sendFields(envelope["body"], "subject", "body", "attendees", "start", "end")
		if _, ok := sendText(event["subject"]); !ok {
			return nil, "", errSendDetails
		}
		if body, ok := event["body"]; ok && !validContent(body) {
			return nil, "", errSendDetails
		}
		for _, key := range []string{"start", "end"} {
			point := sendFields(event[key], "dateTime", "timeZone")
			for _, field := range []string{"dateTime", "timeZone"} {
				if s, ok := sendText(point[field]); !ok || s == "" {
					return nil, "", errSendDetails
				}
			}
		}
		var entries []json.RawMessage
		if json.Unmarshal(event["attendees"], &entries) != nil {
			return nil, "", errSendDetails
		}
		for _, row := range entries {
			attendee := sendFields(row, "emailAddress", "type")
			address := addressFrom(attendee["emailAddress"])
			kind, _ := sendText(attendee["type"])
			if address == "" || (kind != "required" && kind != "optional" && kind != "resource") {
				return nil, "", errSendDetails
			}
			recipients = append(recipients, kind+": "+address)
		}
	default:
		return nil, "", errSendNotReviewed
	}
	if len(recipients) == 0 {
		return nil, "", errSendDetails
	}
	var content bytes.Buffer
	if err := json.Indent(&content, envelope["body"], "", "  "); err != nil {
		return nil, "", errSendDetails
	}
	return recipients, content.String(), nil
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
