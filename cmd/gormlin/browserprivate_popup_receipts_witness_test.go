//go:build ceftrustedinput && windows

package main

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"
	"time"
)

type privatePopupWitnessReceipt struct {
	Level    string `json:"level"`
	Message  string `json:"msg"`
	OpenerID string `json:"opener_tab_id"`
	NewTabID string `json:"tab_id"`
	URLHost  string `json:"url_host"`
	Cause    string `json:"cause"`
	Source   string `json:"source"`
	From     *bool  `json:"from"`
	To       *bool  `json:"to"`
	Millis   *int64 `json:"elapsed_ms"`
}

type privatePopupWitnessReceipts chan privatePopupWitnessReceipt

func (out privatePopupWitnessReceipts) Write(p []byte) (int, error) {
	var header struct {
		Message string `json:"msg"`
	}
	if err := json.Unmarshal(p, &header); err != nil {
		return 0, err
	}
	switch header.Message {
	case "browser private popup opened", "browser private popup blocked", "browser private popup refused",
		"browser private popup setting changed":
		var row privatePopupWitnessReceipt
		if err := json.Unmarshal(p, &row); err != nil {
			return 0, err
		}
		select {
		case out <- row:
		default:
			return 0, fmt.Errorf("private popup witness receipts full")
		}
	}
	return len(p), nil
}

func (out privatePopupWitnessReceipts) expect(t *testing.T, ctx context.Context, level, message string) privatePopupWitnessReceipt {
	t.Helper()
	deadline := time.NewTimer(8 * time.Second)
	defer deadline.Stop()
	select {
	case row := <-out:
		if row.Message != message || row.Level != level {
			t.Fatalf("popup receipt=%+v, want %s %q", row, level, message)
		}
		return row
	case <-deadline.C:
		t.Fatalf("missing %s %q", level, message)
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	return privatePopupWitnessReceipt{}
}

func assertPrivatePopupSetting(t *testing.T, ctx context.Context, receipts privatePopupWitnessReceipts, source string, from, to bool) {
	t.Helper()
	row := receipts.expect(t, ctx, "INFO", "browser private popup setting changed")
	if row.Source != source || row.From == nil || *row.From != from || row.To == nil || *row.To != to {
		t.Fatalf("setting receipt=%+v, want %s change %t -> %t", row, source, from, to)
	}
}
