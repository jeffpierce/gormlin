package config

import (
	"context"
	"encoding/json"
	"strconv"
	"time"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func recordAction(ctx context.Context, tx *ledger.WriteTx, cmd seam.ConfigApplyCommand, digest string, r seam.ConfigApplyReceipt) error {
	raw, err := json.Marshal(r)
	if err != nil {
		return err
	}
	endpoint, err := json.Marshal(cmd.Endpoint)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `INSERT INTO configuration_actions(command_id,request_digest,source,endpoint_json,expected_revision,observed_revision,resulting_revision,outcome,receipt_id,receipt_json,created_at) VALUES(?,?,?,?,?,?,?,?,?,?,?)`, cmd.CommandID, digest, cmd.Source, string(endpoint), strconv.FormatUint(cmd.ExpectedRevision, 10), r.ObservedRevision, r.ResultingRevision, r.Outcome, r.ReceiptID, string(raw), r.CreatedAt.Format(time.RFC3339Nano))
	return err
}
