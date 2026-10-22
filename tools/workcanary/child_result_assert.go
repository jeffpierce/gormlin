package main

import (
	"errors"
	"fmt"
	"strings"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func requireChildRefusal(err error, code seam.Code, cause string) error {
	if err == nil {
		return fmt.Errorf("expected child-result refusal %s/%s", code, cause)
	}
	var value seam.TypedError
	if errors.As(err, &value) {
		if value.Code != code || value.UnderlyingCause.Type != cause {
			return fmt.Errorf("child-result refusal was %s/%s, expected %s/%s", value.Code, value.UnderlyingCause.Type, code, cause)
		}
		return nil
	}
	var pointer *seam.TypedError
	if errors.As(err, &pointer) && pointer != nil && pointer.Code == code && pointer.UnderlyingCause.Type == cause {
		return nil
	}
	return fmt.Errorf("child-result refusal lacks typed cause %s/%s", code, cause)
}

func requireCauseText(err error, text string) error {
	if err == nil || !strings.Contains(err.Error(), text) {
		return fmt.Errorf("child-result failure lacked exact injected cause %q", text)
	}
	return nil
}

func conversationCoordinate(c seam.Conversation) seam.ConversationCoordinate {
	return seam.ConversationCoordinate{ConversationID: c.ConversationID, StandingAgentID: c.StandingAgentID, HeadID: c.HeadID, Generation: c.Generation}
}
