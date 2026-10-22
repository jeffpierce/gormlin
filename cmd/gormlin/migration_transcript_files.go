package main

import (
	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/ledger"
)

func init() { ledger.Register(conversation.TranscriptFileMigration()) }
