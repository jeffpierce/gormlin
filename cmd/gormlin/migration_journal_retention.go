package main

import (
	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/ledger"
)

// Version 109 follows the transcript-file references (108), registered the
// same way in migration_transcript_files.go.
func init() { ledger.Register(conversation.JournalRetentionMigration()) }
