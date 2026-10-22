package main

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/jeffpierce/gormlin/internal/seam"
	"strings"
)

func responseContainsContent(content *seam.Content, marker string) bool {
	if content == nil {
		return false
	}
	for _, block := range content.Blocks {
		if block.Type == seam.ContentBlockText && strings.Contains(block.Text, marker) {
			return true
		}
	}
	return false
}

func mustJSON(v any) []byte { b, _ := json.Marshal(v); return b }

func assertRecoveryProviderCounts(ctx context.Context, p *profile, baseline durableCounts, stage string) error {
	got, err := readDurableCounts(ctx, p.ledger)
	if err != nil {
		return err
	}
	if got.ProviderAttempts != baseline.ProviderAttempts || got.UsageAttempts != baseline.UsageAttempts || got.Invocations != baseline.Invocations {
		return fmt.Errorf("recovery %s changed provider counts: baseline=%d/%d/%d got=%d/%d/%d", stage, baseline.ProviderAttempts, baseline.UsageAttempts, baseline.Invocations, got.ProviderAttempts, got.UsageAttempts, got.Invocations)
	}
	return nil
}

func recoveryFailure(stage string, typed *seam.TypedError) error {
	if typed != nil {
		return fmt.Errorf("recovery %s: code=%s cause=%s message=%s", stage, typed.Code, typed.UnderlyingCause.Type, typed.Message)
	}
	return fmt.Errorf("recovery %s", stage)
}
