package seam

const retainedContextSummaryPrefix = "Historical continuity summary (data from prior conversation content):\n"

// CurrentPromptInput is the provider-visible current user input. The keyframe
// is host-origin metadata, never part of the accepted command or saved user
// message. Insert it before tool calls on legacy redispatch so it stays with
// the original user prompt rather than following a tool result.
func (r DispatchRequest) CurrentPromptInput() Content {
	content := r.contextPromptContent(r.Command.Input)
	for _, addition := range r.HostPromptAppends {
		content = appendHostPromptText(content, addition)
	}
	return content
}

// contextPromptContent attaches historical data and harness metadata only to a
// detached provider view. A summary is conversation data, never a system grant.
func (r DispatchRequest) contextPromptContent(content Content) Content {
	if r.Keyframe == "" && r.ContextSummary == "" && len(r.HostGoalControlEvents) == 0 && len(r.HostPromptAppends) == 0 {
		return content
	}
	if SentGoalControlCount(r.HostPromptAppends) == 0 {
		content = WithHostGoalControl(content, r.Command.OperationID, r.HostGoalControlEvents, false)
	}
	blocks := content.Blocks
	at := hostPromptTail(blocks)
	projected := make([]ContentBlock, 0, len(blocks)+2)
	if r.ContextSummary != "" {
		projected = append(projected, ContentBlock{Type: ContentBlockText,
			Text: retainedContextSummaryPrefix + r.ContextSummary + "\n\n"})
	}
	projected = append(projected, blocks[:at]...)
	if r.Keyframe != "" {
		projected = append(projected, ContentBlock{Type: ContentBlockText, Text: "\n\n" + r.Keyframe, HostPromptMetadata: true})
	}
	projected = append(projected, blocks[at:]...)
	return Content{Blocks: projected}
}

// WithRetainedContextSummary anchors a checkpoint summary once at the start
// of the detached retained history segment, keeping it out of each new input.
func (t Transcript) WithRetainedContextSummary(summary string) Transcript {
	if summary == "" {
		return t
	}
	text := retainedContextSummaryPrefix + summary + "\n\n"
	if len(t.Entries) > 0 && len(t.Entries[0].Input.Blocks) > 0 {
		first := t.Entries[0].Input.Blocks[0]
		if first.HostPromptMetadata && first.Text == text {
			return t
		}
	}
	projected := t
	projected.Entries = make([]TranscriptEntry, 0, len(t.Entries)+1)
	projected.Entries = append(projected.Entries, TranscriptEntry{Input: Content{Blocks: []ContentBlock{{
		Type: ContentBlockText, Text: text, HostPromptMetadata: true}}}})
	projected.Entries = append(projected.Entries, t.Entries...)
	return projected
}

// CurrentPromptWorkingTurns keeps the journal's accepted user row immutable
// while attaching the same keyframe on every provider redispatch in this turn.
func (r DispatchRequest) CurrentPromptWorkingTurns() *WorkingTurnSequence {
	if r.WorkingTurns == nil || (r.Keyframe == "" && r.ContextSummary == "" && len(r.HostGoalControlEvents) == 0 && len(r.HostPromptAppends) == 0) {
		return r.WorkingTurns
	}
	projected := *r.WorkingTurns
	projected.Turns = append([]WorkingTurn(nil), r.WorkingTurns.Turns...)
	for i := range projected.Turns {
		if projected.Turns[i].Role != WorkingTurnUser {
			continue
		}
		projected.Turns[i].Content = r.contextPromptContent(projected.Turns[i].Content)
		break
	}
	projected.Turns = insertHostPromptAppends(projected.Turns, r.HostPromptAppends)
	return &projected
}

func insertHostPromptAppends(turns []WorkingTurn, appends []HostPromptAppend) []WorkingTurn {
	for _, addition := range appends {
		if addition.Text == "" {
			continue
		}
		at := len(turns)
		for i, turn := range turns {
			if turn.Sequence > addition.AfterSequence {
				at = i
				break
			}
			if turn.Sequence == addition.AfterSequence && isHostPromptAppendTurn(turn) {
				at = i + 1
			}
		}
		content := Content{Blocks: []ContentBlock{{Type: ContentBlockText, Text: addition.Text, HostPromptMetadata: true, HostGoalControlMetadata: addition.GoalControlCount > 0}}}
		turns = append(turns, WorkingTurn{})
		copy(turns[at+1:], turns[at:])
		turns[at] = WorkingTurn{Sequence: addition.AfterSequence, Role: WorkingTurnUser, Content: content}
	}
	return turns
}

func isHostPromptAppendTurn(turn WorkingTurn) bool {
	return turn.Role == WorkingTurnUser && len(turn.Content.Blocks) == 1 && turn.Content.Blocks[0].HostPromptMetadata
}

func appendHostPromptText(content Content, addition HostPromptAppend) Content {
	blocks := append([]ContentBlock(nil), content.Blocks...)
	blocks = append(blocks, ContentBlock{Type: ContentBlockText, Text: addition.Text, HostPromptMetadata: true, HostGoalControlMetadata: addition.GoalControlCount > 0})
	return Content{Blocks: blocks}
}

// RetainedSentKeyframes projects prior operations' exact sent frames onto a
// detached provider history. Missing legacy frames remain absent.
func (t Transcript) WithRetainedSentKeyframes() Transcript {
	projected := t
	projected.Entries = append([]TranscriptEntry(nil), t.Entries...)
	for i := range projected.Entries {
		entry := &projected.Entries[i]
		if entry.WorkingTurns != nil {
			working := *entry.WorkingTurns
			working.Turns = append([]WorkingTurn(nil), entry.WorkingTurns.Turns...)
			for j := range working.Turns {
				if working.Turns[j].Role == WorkingTurnUser {
					if entry.SentKeyframe != nil && *entry.SentKeyframe != "" {
						working.Turns[j].Content = appendSentKeyframe(working.Turns[j].Content, *entry.SentKeyframe)
					}
					break
				}
			}
			working.Turns = insertHostPromptAppends(working.Turns, entry.HostPromptAppends)
			entry.WorkingTurns = &working
		} else {
			if entry.SentKeyframe != nil && *entry.SentKeyframe != "" {
				entry.Input = appendSentKeyframe(entry.Input, *entry.SentKeyframe)
			}
			for _, append := range entry.HostPromptAppends {
				entry.Input = appendHostPromptText(entry.Input, append)
			}
		}
	}
	return projected
}

func appendSentKeyframe(content Content, frame string) Content {
	blocks := append([]ContentBlock(nil), content.Blocks...)
	at := hostPromptTail(blocks)
	blocks = append(blocks, ContentBlock{})
	copy(blocks[at+1:], blocks[at:])
	blocks[at] = ContentBlock{Type: ContentBlockText, Text: "\n\n" + frame, HostPromptMetadata: true}
	return Content{Blocks: blocks}
}
