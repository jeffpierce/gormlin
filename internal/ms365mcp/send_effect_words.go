package ms365mcp

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"unicode"
)

func inlineText(text string) string {
	return strings.Map(func(r rune) rune {
		if r == '\n' || r == '\r' || r == '\u2028' || r == '\u2029' {
			return '↵'
		}
		return r
	}, text)
}

func renderSubject(out *strings.Builder, fields sendObject, path string) error {
	raw := fields["subject"]
	if len(raw) == 0 || string(raw) == "null" {
		out.WriteString("Subject: None specified\n")
		return nil
	}
	subject, ok := sendText(raw)
	if !ok {
		return sendProblem(path+".subject", "provide the subject as text")
	}
	fmt.Fprintf(out, "Subject: %s\n", inlineText(subject))
	return nil
}

func renderBody(out *strings.Builder, raw json.RawMessage, path string) error {
	if len(raw) == 0 {
		return nil
	}
	value := sendFields(raw, "contentType", "content")
	format, _ := sendText(value["contentType"])
	text := value["content"]
	body, ok := sendText(text)
	if !ok && len(text) != 0 && string(text) != "null" {
		return sendProblem(path+".content", "provide the message as text")
	}
	label := "Body"
	switch format {
	case "html":
		label = "Body (HTML source, not rendered)"
	case "":
		label = "Body (format not specified)"
	}
	if len(text) == 0 || string(text) == "null" {
		fmt.Fprintf(out, "\n%s: No content specified\n", label)
		return nil
	}
	fmt.Fprintf(out, "\n%s:\n", label)
	for _, line := range strings.Split(strings.ReplaceAll(body, "\r\n", "\n"), "\n") {
		fmt.Fprintf(out, "  %s\n", line)
	}
	return nil
}

func renderRecipients(raw json.RawMessage, role, path string, invite bool, out *strings.Builder) ([]string, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	var rows []json.RawMessage
	if json.Unmarshal(raw, &rows) != nil || rows == nil {
		return nil, sendProblem(path, "expected a list of recipients")
	}
	to := make([]string, 0, len(rows))
	for i, row := range rows {
		var fields sendObject
		if json.Unmarshal(row, &fields) != nil {
			return nil, sendProblem(path, "expected a recipient")
		}
		path := fmt.Sprintf("%s[%d]", path, i)
		address := addressFrom(fields["emailAddress"])
		if address == "" {
			return nil, sendProblem(path+".emailAddress.address", "use a complete email address, not a name or alias")
		}
		label := role
		if invite {
			kind, _ := sendText(fields["type"])
			switch kind {
			case "required":
				label = "Required attendee"
			case "optional":
				label = "Optional attendee"
			case "resource":
				label = "Resource attendee"
			case "":
				if len(fields["type"]) != 0 {
					return nil, sendProblem(path+".type", "choose required, optional, or resource")
				}
				label = "Attendee (type not specified)"
			default:
				return nil, sendProblem(path+".type", "choose required, optional, or resource")
			}
			if len(fields) > 2 {
				fmt.Fprintf(out, "%s details for %s:\n", label, address)
				if err := renderExtras(out, fields, path, "emailAddress", "type"); err != nil {
					return nil, err
				}
			}
		}
		to = append(to, label+": "+address)
	}
	return to, nil
}

func renderAdvancedMessageProperties(out *strings.Builder, fields sendObject, path string, mail bool) error {
	keys := []string{"singleValueExtendedProperties", "multiValueExtendedProperties"}
	if mail {
		keys = append(keys, "internetMessageHeaders")
	}
	var advanced strings.Builder
	for _, key := range keys {
		if raw, supplied := fields[key]; supplied {
			if err := renderField(&advanced, fieldWords(key), raw, 1); err != nil {
				return sendProblem(effectField(path, key), "the field cannot be shown in full")
			}
		}
	}
	if advanced.Len() != 0 {
		out.WriteString("Advanced message properties:\n")
		out.WriteString(advanced.String())
	}
	return nil
}

func renderExtras(out *strings.Builder, fields sendObject, path string, skip ...string) error {
	for _, key := range sortedKeys(fields) {
		if slices.Contains(skip, key) {
			continue
		}
		raw := fields[key]
		// A Graph attachment reference or inline data requires a preview of
		// the attachment itself, not just its metadata.
		if key == "attachments" {
			var rows []json.RawMessage
			if json.Unmarshal(raw, &rows) != nil || len(rows) != 0 {
				return sendProblem(path+".attachments", "the complete attachment cannot be inspected for approval")
			}
		}
		if err := renderField(out, fieldWords(key), raw, 0); err != nil {
			return sendProblem(effectField(path, key), "the field cannot be shown in full")
		}
	}
	return nil
}

func renderField(out *strings.Builder, label string, raw json.RawMessage, depth int) error {
	indent := strings.Repeat("  ", depth)
	switch raw[0] {
	case '{':
		var fields sendObject
		if err := json.Unmarshal(raw, &fields); err != nil {
			return err
		}
		if len(fields) == 0 {
			fmt.Fprintf(out, "%s%s: None\n", indent, label)
			return nil
		}
		fmt.Fprintf(out, "%s%s:\n", indent, label)
		for _, key := range sortedKeys(fields) {
			if err := renderField(out, fieldWords(key), fields[key], depth+1); err != nil {
				return err
			}
		}
	case '[':
		var rows []json.RawMessage
		if err := json.Unmarshal(raw, &rows); err != nil {
			return err
		}
		if len(rows) == 0 {
			fmt.Fprintf(out, "%s%s: None\n", indent, label)
			return nil
		}
		fmt.Fprintf(out, "%s%s:\n", indent, label)
		for i, row := range rows {
			if err := renderField(out, fmt.Sprintf("Item %d", i+1), row, depth+1); err != nil {
				return err
			}
		}
	case '"':
		value, ok := sendText(raw)
		if !ok {
			return errSendDetails
		}
		if strings.ContainsAny(value, "\r\n") {
			fmt.Fprintf(out, "%s%s:\n", indent, label)
			for _, line := range strings.Split(strings.ReplaceAll(value, "\r\n", "\n"), "\n") {
				fmt.Fprintf(out, "%s  %s\n", indent, line)
			}
		} else {
			fmt.Fprintf(out, "%s%s: %s\n", indent, label, value)
		}
	default:
		text := string(raw)
		switch text {
		case "true":
			text = "Yes"
		case "false":
			text = "No"
		case "null":
			text = "Not set"
		}
		fmt.Fprintf(out, "%s%s: %s\n", indent, label, text)
	}
	return nil
}

func fieldWords(key string) string {
	switch key {
	case "isOnlineMeeting":
		return "Online meeting"
	case "isAllDay":
		return "All-day event"
	case "isReminderOn":
		return "Reminder on"
	case "isDeliveryReceiptRequested":
		return "Delivery receipt requested"
	case "displayName":
		return "Name"
	}
	var b strings.Builder
	for i, r := range key {
		if i == 0 {
			b.WriteRune(unicode.ToUpper(r))
			continue
		}
		if unicode.IsUpper(r) {
			b.WriteByte(' ')
			r = unicode.ToLower(r)
		}
		b.WriteRune(r)
	}
	return b.String()
}
