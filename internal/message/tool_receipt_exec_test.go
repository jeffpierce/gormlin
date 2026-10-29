package message

import (
	"testing"

	"github.com/jeffpierce/gormlin/internal/tools"
)

// An exec killed by its deadline exits 1 because it was killed; the receipt
// names the job's outcome and reason, as witnessed on four-homes-13.
func TestExecReceiptNamesStoppedJobNotKillStatus(t *testing.T) {
	data := []byte(`{"outcome":"cancelled","reason_code":"cancel_requested_group_stopped","exit_code":1}`)
	result := tools.ToolResult{IsError: true, Content: string(data), Blocks: []tools.Block{{Type: tools.BlockTypeJSON, Data: data}}}
	if _, cause := toolReceiptFailure("exec", result); cause != "job cancelled: cancel_requested_group_stopped" {
		t.Fatalf("cause = %q", cause)
	}
	failed := []byte(`{"outcome":"failed","reason_code":"exit_nonzero","exit_code":3}`)
	result = tools.ToolResult{IsError: true, Content: string(failed), Blocks: []tools.Block{{Type: tools.BlockTypeJSON, Data: failed}}}
	if _, cause := toolReceiptFailure("exec", result); cause != "command exited with status 3" {
		t.Fatalf("failed command cause = %q", cause)
	}
}
