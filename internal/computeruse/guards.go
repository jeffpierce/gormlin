package computeruse

import (
	"errors"
	"os"
	"slices"
	"strings"
)

// PromptProbe reports which operator prompt is open ("" when none): a WebMCP
// consent, a policy hold awaiting a ruling, or an ask_user question. It is
// read live at every input action.
type PromptProbe func() string

// refusalError is a refusal with its own cause token and a message that names
// what the operator or agent needs to know.
type refusalError struct{ cause, message string }

func (e *refusalError) Error() string { return e.cause + ": " + e.message }

func refusedFrom(err error) Response {
	var re *refusalError
	if errors.As(err, &re) {
		return Response{Cause: re.cause, Message: re.message}
	}
	return refused(err.Error())
}

// SetHolders installs the live holder list the host reads at every start.
func (s *Service) SetHolders(holders func() []string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.holders = holders
}

// SetPromptProbe installs the operator-prompt probe. Until it is installed,
// input actions are refused with operator_prompt_state_unavailable.
func (s *Service) SetPromptProbe(probe PromptProbe) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.prompts = probe
}

// holderError refuses an owner who is not a configured holder. A missing
// holder source refuses with that cause.
func (s *Service) holderError(owner Owner) error {
	s.mu.Lock()
	holders := s.holders
	s.mu.Unlock()
	if holders == nil {
		return &refusalError{"computer_use_holders_unavailable", "computer_use is held by no agent (the holder list is unavailable)"}
	}
	list := holders()
	if owner.AgentID != "" && slices.Contains(list, owner.AgentID) {
		return nil
	}
	held := "no agent (the holder list is empty)"
	if len(list) > 0 {
		held = strings.Join(list, ", ")
	}
	s.log.Info("computer use refused", "module", "computeruse", "receipt", true, "operation_id", owner.OperationID,
		"agent_id", owner.AgentID, "cause", "not_computer_use_holder", "holders", list)
	return &refusalError{"not_computer_use_holder", "computer_use is held by " + held}
}

// promptRefusal refuses an input action while an operator prompt is open, so
// an agent cannot answer a prompt that is waiting for the operator.
func (s *Service) promptRefusal(req Request) (Response, bool) {
	s.mu.Lock()
	probe := s.prompts
	s.mu.Unlock()
	if probe == nil {
		return Response{Cause: "operator_prompt_state_unavailable", Message: "computer_use input is refused because the operator-prompt state is unavailable"}, true
	}
	kind := probe()
	if kind == "" {
		return Response{}, false
	}
	s.log.Info("computer use refused", "module", "computeruse", "receipt", true, "action", req.Action,
		"cause", "operator_prompt_open", "prompt", kind)
	return Response{Cause: "operator_prompt_open", Message: "an operator prompt is open (" + kind + "); the operator answers it, computer_use input waits"}, true
}

// ownProcessWindow is true for a window owned by this Gormlin process.
func ownProcessWindow(w *Window) bool {
	return w != nil && w.ProcessID == uint32(os.Getpid())
}

// hideOwnWindows drops Gormlin's own windows from a windows listing and
// refuses a single-window read of one. It reports whether the response was
// replaced by a refusal.
func (s *Service) hideOwnWindows(req Request, response *Response) bool {
	if ownProcessWindow(response.Window) {
		s.log.Info("computer use refused", "module", "computeruse", "receipt", true, "action", req.Action,
			"cause", "target_window_is_gormlin", "window_id", response.Window.ID)
		*response = Response{Cause: "target_window_is_gormlin", Message: "computer_use does not target Gormlin's own windows"}
		return true
	}
	kept := response.Windows[:0:0]
	for i := range response.Windows {
		if !ownProcessWindow(&response.Windows[i]) {
			kept = append(kept, response.Windows[i])
		}
	}
	if hidden := len(response.Windows) - len(kept); hidden > 0 {
		s.log.Info("computer use window list filtered", "module", "computeruse", "receipt", true, "hidden_own_windows", hidden)
		response.Windows = kept
	}
	return false
}
