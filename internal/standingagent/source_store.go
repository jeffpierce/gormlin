package standingagent

import (
	"context"
	"database/sql"
	"errors"
	"math"
	"time"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// WriteSourceTx records only the election identity and Palace snapshot
// coordinates. The caller owns the configuration revision in the same writer.
func WriteSourceTx(ctx context.Context, tx *ledger.WriteTx, source seam.StandingAgentElectedSource) error {
	if tx == nil || ValidateElectedSource(source) != nil {
		return unavailable("definition_source_invalid")
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	if _, err := tx.Exec(ctx, `INSERT OR IGNORE INTO standing_agents(standing_agent_id,created_at) VALUES(?,?)`,
		string(source.StandingAgentID), now); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, `INSERT INTO standing_agent_definition_sources
    (standing_agent_id,definition_revision,database,memory_id,snapshot_digest,body_digest,definition_digest,config_revision,captured_at)
    VALUES(?,?,?,?,?,?,?,?,?)`, string(source.StandingAgentID), int64(source.Revision), source.Reference.Database,
		source.Reference.MemoryID, source.Reference.Digest, source.BodyDigest, source.DefinitionDigest,
		int64(source.ConfigRevision), now)
	return err
}

// ReadSource returns the exact elected reference. It never falls back to the
// mutable Palace memory or the historical ledger-body definition table.
func ReadSource(ctx context.Context, q QueryRowReader, id seam.OpaqueID, revision uint64) (*seam.StandingAgentElectedSource, error) {
	if q == nil || ValidateID(id) != nil || revision == 0 || revision > math.MaxInt64 {
		return nil, unavailable("definition_source_lookup_invalid")
	}
	var row seam.StandingAgentElectedSource
	var storedID, capturedAt string
	var storedRevision, configRevision int64
	err := q.QueryRow(ctx, `SELECT standing_agent_id,definition_revision,database,memory_id,snapshot_digest,body_digest,definition_digest,config_revision,captured_at
    FROM standing_agent_definition_sources WHERE standing_agent_id=? AND definition_revision=?`, string(id), int64(revision)).
		Scan(&storedID, &storedRevision, &row.Reference.Database, &row.Reference.MemoryID,
			&row.Reference.Digest, &row.BodyDigest, &row.DefinitionDigest, &configRevision, &capturedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, unavailable("definition_source_not_found")
	}
	if err != nil {
		return nil, err
	}
	row.StandingAgentID, row.Revision, row.ConfigRevision = seam.OpaqueID(storedID), uint64(storedRevision), uint64(configRevision)
	if row.StandingAgentID != id || row.Revision != revision || capturedAt == "" || ValidateElectedSource(row) != nil {
		return nil, unavailable("definition_source_corrupt")
	}
	return &row, nil
}
