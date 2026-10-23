package main

import (
	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/ledger"
)

// The complete host composes work origins, wakes and common frame ownership
// after the existing domains.
// Conversation-only consumers do not acquire unrelated migration gaps merely
// by importing the conversation authority.
func init() {
	ledger.Register(conversation.ChildAdmissionMigration())
	ledger.Register(conversation.WakeAdmissionMigration())
	ledger.Register(conversation.WorkFrameMigration())
	ledger.Register(conversation.WorkDispatchMigration())
	ledger.Register(conversation.WorkAdmissionDecisionMigration())
	ledger.Register(conversation.ChildResultMigration())
	ledger.Register(conversation.ChildResultCaptureRefusalMigration())
	ledger.Register(conversation.WorkExecutionMigration())
	ledger.Register(conversation.ChildStopMigration())
}
