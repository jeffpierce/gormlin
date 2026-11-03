package webfetch

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"strings"
)

// target is a validated fetch request: an absolute http(s) URL with a host
// and no embedded credentials.
type target struct {
	URL  string
	Host string
}

func parseTarget(raw json.RawMessage) (target, error) {
	var p struct {
		URL string `json:"url"`
	}
	if len(raw) > maxURLBytes+256 {
		return target{}, errors.New(actionName + " arguments are too large")
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&p); err != nil {
		return target{}, errors.New(actionName + ` takes one argument besides action: {"url": "<http or https URL>"}`)
	}
	if dec.Decode(new(any)) != io.EOF {
		return target{}, errors.New(actionName + " arguments contain trailing data")
	}
	text := strings.TrimSpace(p.URL)
	if text == "" || len(text) > maxURLBytes {
		return target{}, fmt.Errorf("url must be 1 to %d bytes", maxURLBytes)
	}
	u, err := url.Parse(text)
	if err != nil {
		// url.Error embeds the whole raw URL; carry only its reason.
		var ue *url.Error
		if errors.As(err, &ue) {
			err = ue.Err
		}
		return target{}, fmt.Errorf("url is not valid: %v", err)
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return target{}, fmt.Errorf("bad scheme %q: only http and https can be fetched", u.Scheme)
	}
	if u.Hostname() == "" {
		return target{}, errors.New("url has no host")
	}
	if u.User != nil {
		return target{}, errors.New("url must not contain credentials")
	}
	u.Scheme = scheme
	return target{URL: u.String(), Host: u.Hostname()}, nil
}
