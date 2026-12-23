package browser

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"unicode/utf16"

	"github.com/jeffpierce/gormlin/internal/browser/dom"
)

const (
	maxBatchSteps = 20
	// maxStepSelector is the bound the native reads put on a selector.
	maxStepSelector = 1024
	batchActions    = "click_selector, type_into_selector, select_option, scroll, evaluate, read_page, screenshot"
)

// batchCall is one checked step: the arguments of a single browser call.
type batchCall struct {
	action string
	raw    json.RawMessage
}

// parseBatch checks every step before any of them runs. Messages name the
// step and the field, never a typed text or a script.
func parseBatch(arguments json.RawMessage) ([]batchCall, error) {
	refuse := func(message string, cause error) ([]batchCall, error) {
		return nil, newError(CodeUnknown, "batch", message+" Nothing was run.", cause)
	}
	// Use the same case-sensitive keys as tier admission. A struct would
	// allow a second "Actions" field to replace the list we checked.
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(arguments, &fields); err != nil {
		return refuse("batch takes only actions, a list of steps ("+err.Error()+").", err)
	}
	for field := range fields {
		if field != "action" && field != "actions" {
			return refuse(fmt.Sprintf("batch takes only actions, a list of steps (unknown field %.60q).", field), nil)
		}
	}
	var actions []json.RawMessage
	if raw, ok := fields["actions"]; ok {
		if err := json.Unmarshal(raw, &actions); err != nil {
			return refuse("batch takes only actions, a list of steps ("+err.Error()+").", err)
		}
	}
	if len(actions) < 1 || len(actions) > maxBatchSteps {
		return refuse(fmt.Sprintf("actions must hold 1 to %d steps; it holds %d.", maxBatchSteps, len(actions)), nil)
	}
	calls := make([]batchCall, 0, len(actions))
	for index, raw := range actions {
		var params map[string]any
		if err := json.Unmarshal(raw, &params); err != nil || params == nil {
			return refuse(fmt.Sprintf("actions[%d] must be an object with the arguments of one browser call.", index), nil)
		}
		action := stringParam(params, "action")
		if !batchAction(action) {
			return refuse(fmt.Sprintf("actions[%d]: %.40q cannot run in a batch; a step is one of %s.", index, action, batchActions), nil)
		}
		if err := checkStepArguments(action, params); err != nil {
			return refuse(fmt.Sprintf("actions[%d] (%s): %s.", index, action, err.Error()), nil)
		}
		calls = append(calls, batchCall{action: action, raw: raw})
	}
	return calls, nil
}

func batchAction(action string) bool {
	switch action {
	case "click_selector", "type_into_selector", "select_option", "scroll", "evaluate", "read_page", "screenshot":
		return true
	}
	return false
}

// browserFields are the arguments a single browser call accepts.
var browserFields = sync.OnceValue(func() map[string]json.RawMessage {
	var schema struct {
		Properties map[string]json.RawMessage `json:"properties"`
	}
	_ = json.Unmarshal([]byte(browserSchema), &schema)
	delete(schema.Properties, "actions")
	return schema.Properties
})

// checkStepArguments refuses what the step's own action would refuse from its
// arguments alone.
func checkStepArguments(action string, params map[string]any) error {
	for field := range params {
		if _, known := browserFields()[field]; !known {
			return fmt.Errorf("field %.60q is not accepted", field)
		}
	}
	for _, field := range []string{"selector", "text", "script", "format", "option_text", "option_value", "match_mode"} {
		if value, present := params[field]; present && value != nil {
			if _, ok := value.(string); !ok {
				return fmt.Errorf("%s must be a string", field)
			}
		}
	}
	switch action {
	case "click_selector", "type_into_selector", "select_option":
		if err := checkStepSelector(strings.TrimSpace(stringParam(params, "selector"))); err != nil {
			return err
		}
	}
	switch action {
	case "type_into_selector":
		if submit, present := params["submit"]; present && submit != nil {
			if _, ok := submit.(bool); !ok {
				return errors.New("submit must be true or false")
			}
		}
		_, err := requireString(params, "text")
		return err
	case "select_option":
		if stringParam(params, "option_text") == "" && stringParam(params, "option_value") == "" {
			return errors.New("option_text or option_value is required")
		}
		if mode := stringParam(params, "match_mode"); mode != "" && mode != "exact" && mode != "contains" {
			return errors.New("match_mode must be exact or contains")
		}
	case "scroll":
		_, _, err := scrollArguments(params)
		return err
	case "evaluate":
		script := stringParam(params, "script")
		if strings.TrimSpace(script) == "" {
			return errors.New("script is required")
		}
		if units := len(utf16.Encode([]rune(script))); units > dom.MaxScriptUnits {
			return fmt.Errorf("script is %d characters, over the limit of %d", units, dom.MaxScriptUnits)
		}
	case "read_page":
		format := stringParam(params, "format")
		if format == "" {
			format = "text"
		}
		if format != "text" && format != "elements" {
			return errors.New("format must be text or elements")
		}
		args, err := parseSnapshotArgs(params, format, format == "elements")
		if err != nil || args.selector == "" {
			return err
		}
		if strings.TrimSpace(args.selector) == "" {
			return errors.New("selector is empty")
		}
		return checkStepSelector(args.selector)
	}
	return nil
}

func checkStepSelector(selector string) error {
	if selector == "" {
		return errors.New("selector is required")
	}
	if len(selector) > maxStepSelector {
		return fmt.Errorf("selector is %d bytes, over the limit of %d", len(selector), maxStepSelector)
	}
	return nil
}
