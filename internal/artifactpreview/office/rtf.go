package office

import (
	"context"
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

var rtfColorRE = regexp.MustCompile("\\\\red([0-9]+)\\\\green([0-9]+)\\\\blue([0-9]+)")

func renderRTF(ctx context.Context, data []byte) (Document, error) {
	if len(data) > maxArchiveBytes {
		return Document{}, previewError(ErrArchiveLimit, fmt.Errorf("RTF exceeds input limit"))
	}
	if err := checkDocumentContext(ctx); err != nil {
		return Document{}, err
	}
	if !strings.HasPrefix(strings.TrimSpace(string(data)), "{\\rtf") {
		return Document{}, previewError(ErrInvalidInput, fmt.Errorf("missing RTF header"))
	}
	html, notes, err := parseRTF(ctx, string(data))
	if err != nil {
		return Document{}, err
	}
	result := documentShell(html)
	if err := checkOutputSize(len(result)); err != nil {
		return Document{}, err
	}
	return Document{HTML: result, Fidelity: Approximate, Notes: notes}, nil
}

func parseRTF(ctx context.Context, src string) (string, []string, error) {
	colors := []string{""}
	if i := strings.Index(src, "\\colortbl"); i >= 0 {
		if end := strings.Index(src[i:], "}"); end > 0 {
			for _, m := range rtfColorRE.FindAllStringSubmatch(src[i:i+end], -1) {
				r, g, b := atoi(m[1]), atoi(m[2]), atoi(m[3])
				if r < 256 && g < 256 && b < 256 {
					colors = append(colors, fmt.Sprintf("#%02x%02x%02x", r, g, b))
				}
			}
		}
	}
	type style struct {
		b, i, u, s, skip bool
		size, color      int
	}
	stack := []style{{size: 24}}
	var out strings.Builder
	notes := []string{}
	paragraph := false
	uc, skipFallback := 1, 0
	var outputErr error
	flush := func(text string) {
		if text == "" || stack[len(stack)-1].skip {
			return
		}
		st := stack[len(stack)-1]
		if !paragraph {
			out.WriteString("<p>")
			paragraph = true
		}
		if st.b {
			text = "<strong>" + text + "</strong>"
		}
		if st.i {
			text = "<em>" + text + "</em>"
		}
		if st.u {
			text = "<u>" + text + "</u>"
		}
		if st.s {
			text = "<s>" + text + "</s>"
		}
		css := ""
		if st.size > 0 && st.size != 24 {
			css += fmt.Sprintf("font-size:%.1fpt;", float64(st.size)/2)
		}
		if st.color > 0 && st.color < len(colors) {
			css += "color:" + colors[st.color] + ";"
		}
		if css != "" {
			text = "<span style=\"" + css + "\">" + text + "</span>"
		}
		out.WriteString(text)
		if out.Len() > maxOutputBytes {
			outputErr = previewError(ErrOutputLimit, fmt.Errorf("RTF rendered output exceeds %d bytes", maxOutputBytes))
		}
	}
	closeP := func() {
		if paragraph {
			out.WriteString("</p>")
			paragraph = false
		}
	}
	emitText := func(s string) {
		if skipFallback > 0 {
			runes := []rune(s)
			n := skipFallback
			if n > len(runes) {
				n = len(runes)
			}
			skipFallback -= n
			s = string(runes[n:])
		}
		if out.Len()+escapedHTMLSize(s)+128 > maxOutputBytes {
			outputErr = previewError(ErrOutputLimit, fmt.Errorf("RTF rendered output exceeds %d bytes", maxOutputBytes))
			return
		}
		flush(esc(s))
	}
	for i := 0; i < len(src); {
		if outputErr != nil {
			return "", nil, outputErr
		}
		if i&0x3fff == 0 {
			if err := checkDocumentContext(ctx); err != nil {
				return "", nil, err
			}
		}
		c := src[i]
		if c == '{' {
			if len(stack) >= 256 {
				return "", nil, previewError(ErrArchiveLimit, fmt.Errorf("RTF group nesting exceeds 256"))
			}
			stack = append(stack, stack[len(stack)-1])
			i++
			continue
		}
		if c == '}' {
			if len(stack) > 1 {
				stack = stack[:len(stack)-1]
			}
			i++
			continue
		}
		if c != '\\' {
			if c == '\r' || c == '\n' {
				i++
				continue
			}
			j := i
			for j < len(src) && src[j] != '\\' && src[j] != '{' && src[j] != '}' && src[j] != '\r' && src[j] != '\n' {
				j++
			}
			emitText(src[i:j])
			i = j
			continue
		}
		i++
		if i >= len(src) {
			break
		}
		sym := src[i]
		if sym == '\\' || sym == '{' || sym == '}' {
			emitText(string(sym))
			i++
			continue
		}
		if sym == '\'' && i+2 < len(src) {
			v, e := strconv.ParseUint(src[i+1:i+3], 16, 8)
			if e == nil {
				emitText(string(rune(v)))
			}
			i += 3
			continue
		}
		if sym == '*' {
			stack[len(stack)-1].skip = true
			i++
			continue
		}
		if !((sym >= 'a' && sym <= 'z') || (sym >= 'A' && sym <= 'Z')) {
			if sym == '~' {
				flush("&nbsp;")
			} else if sym == '_' {
				flush("-")
			}
			i++
			continue
		}
		start := i
		for i < len(src) && ((src[i] >= 'a' && src[i] <= 'z') || (src[i] >= 'A' && src[i] <= 'Z')) {
			i++
		}
		word := src[start:i]
		if i < len(src) && src[i] == '-' {
			i++
		}
		ns := i
		for i < len(src) && src[i] >= '0' && src[i] <= '9' {
			i++
		}
		hasArg := i > ns
		arg, _ := strconv.Atoi(src[ns:i])
		if i < len(src) && src[i] == ' ' {
			i++
		}
		st := &stack[len(stack)-1]
		switch word {
		case "fonttbl", "stylesheet", "info", "colortbl", "pict", "object", "objdata", "filetbl", "datastore", "fldinst":
			st.skip = true
		case "field":
			unsupported(&notes, "RTF field")
		case "b":
			st.b = arg != 0 || !hasArg
		case "i":
			st.i = arg != 0 || !hasArg
		case "ul":
			st.u = arg != 0 || !hasArg
		case "ulnone":
			st.u = false
		case "strike":
			st.s = arg != 0 || !hasArg
		case "fs":
			if arg > 0 && arg < 200 {
				st.size = arg
			}
		case "cf":
			if arg >= 0 {
				st.color = arg
			}
		case "plain":
			*st = style{size: 24}
		case "uc":
			if arg >= 0 && arg < 8 {
				uc = arg
			}
		case "u":
			if arg < 0 {
				arg += 65536
			}
			flush(esc(string(rune(arg))))
			skipFallback = uc
		case "par":
			closeP()
		case "line":
			flush("<br>")
		case "page":
			closeP()
			out.WriteString("<hr class=\"page-break\">")
		case "tab":
			flush("&#9;")
		case "emdash":
			flush("—")
		case "endash":
			flush("–")
		case "bullet":
			flush("•")
		case "ansi", "mac", "pc", "pca", "rtf", "ansicpg", "deff", "deflang", "paperw", "paperh", "margl", "margr", "margt", "margb", "li", "ri", "fi", "sb", "sa", "sl", "keep", "keepn", "widowctrl", "viewkind", "viewscale", "fet", "pard", "red", "green", "blue":
		}
	}
	closeP()
	return out.String(), notes, nil
}
