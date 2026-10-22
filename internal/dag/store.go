package dag

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log/slog"
	"time"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/objects"
	"github.com/jeffpierce/gormlin/internal/seam"
)

const (
	producerKind     = "dag.run"
	producerRevision = int64(1)
	maxTasks         = 32
	maxEdges         = 256
	maxAttempts      = 8
	maxLogs          = 1000
	maxRecentLogs    = 100
	maxPage          = 100
)

type StoreConfig struct {
	Ledger           *ledger.Ledger
	Conversations    *conversation.Store
	Configuration    *config.Authority
	Lifetime         context.Context
	Logger           *slog.Logger
	WorkerWaiting    func(seam.OpaqueID, string) bool
	Objects          *objects.Store
	ResolveWorkspace WorkspaceResolver
}

type Store struct {
	ledger           *ledger.Ledger
	conversations    *conversation.Store
	configuration    *config.Authority
	lifetime         context.Context
	log              *slog.Logger
	workerWaiting    func(seam.OpaqueID, string) bool
	objects          *objects.Store
	resolveWorkspace WorkspaceResolver
}

type CancelWork struct {
	CommandID    seam.OpaqueID
	RunID        seam.OpaqueID
	TaskID       seam.OpaqueID
	AttemptID    seam.OpaqueID
	WorkOriginID seam.OpaqueID
}

func NewStore(c StoreConfig) (*Store, error) {
	if c.Ledger == nil || c.Conversations == nil || c.Configuration == nil {
		return nil, errors.New("dag: ledger, conversation store, and configuration are required")
	}
	if c.Lifetime == nil {
		c.Lifetime = context.Background()
	}
	if err := c.Lifetime.Err(); err != nil {
		return nil, err
	}
	if c.Logger == nil {
		c.Logger = slog.Default()
	}
	c.Conversations.SetWorkBindingValidator(c.Configuration.ValidateWorkBinding)
	c.Conversations.SetWorkRouteModelValidators(c.Configuration.ValidateWorkRouteModel, c.Configuration.ValidateWorkRouteModelDispatch)
	return &Store{ledger: c.Ledger, conversations: c.Conversations, configuration: c.Configuration, lifetime: c.Lifetime, log: c.Logger, workerWaiting: c.WorkerWaiting, objects: c.Objects, resolveWorkspace: c.ResolveWorkspace}, nil
}

func init() { ledger.Register(dagMigration()) }

func dagMigration() ledger.Migration {
	return ledger.Migration{Version: 30, Name: "dag-canonical-store", SQL: []string{
		`CREATE TABLE dag_catalog (singleton INTEGER PRIMARY KEY CHECK(singleton=1), revision INTEGER NOT NULL CHECK(revision>=0))`,
		`INSERT INTO dag_catalog(singleton,revision) VALUES(1,0)`,
		`CREATE TABLE dag_runs (run_id TEXT PRIMARY KEY, sequence INTEGER NOT NULL UNIQUE, principal_id TEXT NOT NULL REFERENCES conversation_principals(principal_id), endpoint_json TEXT NOT NULL, attachment_id TEXT NOT NULL REFERENCES conversation_attachments(attachment_id), attachment_revision INTEGER NOT NULL, parent_conversation_id TEXT NOT NULL REFERENCES conversations(conversation_id), parent_standing_agent_id TEXT NOT NULL, parent_head_id TEXT NOT NULL, parent_generation INTEGER NOT NULL, parent_binding_json TEXT NOT NULL, definition_digest TEXT NOT NULL, definition_json TEXT NOT NULL, title TEXT NOT NULL, state TEXT NOT NULL, revision INTEGER NOT NULL CHECK(revision>0), command_id TEXT NOT NULL UNIQUE, command_digest TEXT NOT NULL, created_at TEXT NOT NULL)`,
		`CREATE INDEX dag_runs_principal_sequence ON dag_runs(principal_id,sequence)`,
		`CREATE TABLE dag_tasks (task_id TEXT PRIMARY KEY, run_id TEXT NOT NULL REFERENCES dag_runs(run_id) ON DELETE CASCADE, task_key TEXT NOT NULL, spec_json TEXT NOT NULL, binding_json TEXT NOT NULL, state TEXT NOT NULL, reason TEXT NOT NULL DEFAULT '', current_attempt_id TEXT NULL, UNIQUE(run_id,task_key))`,
		`CREATE TABLE dag_edges (run_id TEXT NOT NULL REFERENCES dag_runs(run_id) ON DELETE CASCADE, parent_task_id TEXT NOT NULL REFERENCES dag_tasks(task_id) ON DELETE CASCADE, child_task_id TEXT NOT NULL REFERENCES dag_tasks(task_id) ON DELETE CASCADE, PRIMARY KEY(run_id,parent_task_id,child_task_id))`,
		`CREATE TABLE dag_attempts (attempt_id TEXT PRIMARY KEY, run_id TEXT NOT NULL REFERENCES dag_runs(run_id) ON DELETE CASCADE, task_id TEXT NOT NULL REFERENCES dag_tasks(task_id) ON DELETE CASCADE, ordinal INTEGER NOT NULL CHECK(ordinal BETWEEN 1 AND 8), state TEXT NOT NULL, work_origin_id TEXT NULL UNIQUE REFERENCES work_origins(work_origin_id), child_json TEXT NULL, child_receipt_id TEXT NULL, config_revision INTEGER NOT NULL, operation_id TEXT NULL, cancel_requested INTEGER NOT NULL DEFAULT 0 CHECK(cancel_requested IN(0,1)), cancel_response TEXT NOT NULL DEFAULT '', reason TEXT NOT NULL DEFAULT '', created_at TEXT NOT NULL, UNIQUE(task_id,ordinal))`,
		`CREATE TABLE dag_dependencies (attempt_id TEXT NOT NULL REFERENCES dag_attempts(attempt_id) ON DELETE CASCADE, parent_task_id TEXT NOT NULL REFERENCES dag_tasks(task_id) ON DELETE CASCADE, parent_attempt_id TEXT NOT NULL REFERENCES dag_attempts(attempt_id), result_id TEXT NOT NULL, receipt_id TEXT NOT NULL, PRIMARY KEY(attempt_id,parent_task_id))`,
		`CREATE TABLE dag_results (attempt_id TEXT NOT NULL REFERENCES dag_attempts(attempt_id) ON DELETE CASCADE, result_id TEXT NOT NULL, receipt_id TEXT NOT NULL, result_sequence INTEGER NOT NULL, source_json TEXT NOT NULL, outcome TEXT NOT NULL, observed_at TEXT NOT NULL, PRIMARY KEY(attempt_id,result_id), UNIQUE(attempt_id,source_json))`,
		`CREATE TABLE dag_commands (command_id TEXT PRIMARY KEY, principal_id TEXT NOT NULL REFERENCES conversation_principals(principal_id), request_digest TEXT NOT NULL, mutation_json TEXT NOT NULL, created_at TEXT NOT NULL)`,
		`CREATE TABLE dag_cancels (command_id TEXT PRIMARY KEY, run_id TEXT NOT NULL REFERENCES dag_runs(run_id) ON DELETE CASCADE, task_id TEXT NOT NULL REFERENCES dag_tasks(task_id) ON DELETE CASCADE, attempt_id TEXT NOT NULL REFERENCES dag_attempts(attempt_id), work_origin_id TEXT NOT NULL, response TEXT NOT NULL DEFAULT '', created_at TEXT NOT NULL)`,
		`CREATE TABLE dag_logs (run_id TEXT NOT NULL REFERENCES dag_runs(run_id) ON DELETE CASCADE, sequence INTEGER NOT NULL, task_id TEXT NOT NULL DEFAULT '', attempt_id TEXT NOT NULL DEFAULT '', event TEXT NOT NULL, reason TEXT NOT NULL DEFAULT '', created_at TEXT NOT NULL, PRIMARY KEY(run_id,sequence))`,
		`CREATE INDEX dag_attempts_run_state ON dag_attempts(run_id,state)`,
		`CREATE INDEX dag_results_attempt_sequence ON dag_results(attempt_id,result_sequence)`,
	}}
}

func digest(v any) (string, []byte, error) {
	b, err := json.Marshal(v)
	if err != nil {
		return "", nil, err
	}
	s := sha256.Sum256(b)
	return hex.EncodeToString(s[:]), b, nil
}
func rawDigest(b []byte) string { sum := sha256.Sum256(b); return hex.EncodeToString(sum[:]) }
func now() string               { return time.Now().UTC().Format(time.RFC3339Nano) }

func typed(code seam.Code, phase seam.Phase, typ, msg string) error {
	return seam.TypedError{Code: code, Phase: phase, Retryability: seam.RetryNever, Fallback: seam.FallbackNever, Resumption: seam.ResumptionNone, Presentation: seam.PresentationUserAction, Message: msg, UnderlyingCause: seam.UnderlyingCause{Source: "internal/dag", Type: typ}}
}
func invalid(typ, msg string) error {
	return typed(seam.CodeDAGInvalid, seam.PhaseValidation, typ, msg)
}
func conflict(typ, msg string) error {
	return typed(seam.CodeDAGConflict, seam.PhaseValidation, typ, msg)
}
func held(typ, msg string) error { return typed(seam.CodeDAGHeld, seam.PhaseValidation, typ, msg) }

func (s *Store) bump(ctx context.Context, tx *ledger.WriteTx) (int64, error) {
	if _, err := tx.Exec(ctx, "UPDATE dag_catalog SET revision=revision+1 WHERE singleton=1"); err != nil {
		return 0, err
	}
	var v int64
	err := tx.QueryRow(ctx, "SELECT revision FROM dag_catalog WHERE singleton=1").Scan(&v)
	return v, err
}
func (s *Store) revision(ctx context.Context, q interface {
	QueryRow(context.Context, string, ...any) *sql.Row
}) (int64, error) {
	var v int64
	err := q.QueryRow(ctx, "SELECT revision FROM dag_catalog WHERE singleton=1").Scan(&v)
	return v, err
}

func (s *Store) OpenWorkProducer(ctx, lifetime context.Context, runID seam.OpaqueID) (*conversation.WorkProducer, seam.WorkProducerIdentity, error) {
	var id seam.WorkProducerIdentity
	tx, err := s.ledger.BeginRead(ctx)
	if err != nil {
		return nil, id, err
	}
	var principal, agent, conv, def, defJSON string
	err = tx.QueryRow(ctx, "SELECT principal_id,parent_standing_agent_id,parent_conversation_id,definition_digest,definition_json FROM dag_runs WHERE run_id=?", string(runID)).Scan(&principal, &agent, &conv, &def, &defJSON)
	tx.Close()
	if err != nil {
		return nil, id, err
	}
	if rawDigest([]byte(defJSON)) != def {
		return nil, id, invalid("definition_digest", "DAG run definition digest is invalid")
	}
	var livePrincipal, liveStanding string
	tx, err = s.ledger.BeginRead(ctx)
	if err != nil {
		return nil, id, err
	}
	err = tx.QueryRow(ctx, "SELECT p.principal_id,c.standing_agent_id FROM conversation_principals p JOIN conversations c ON c.conversation_id=? WHERE p.singleton=1", conv).Scan(&livePrincipal, &liveStanding)
	tx.Close()
	if err != nil || livePrincipal != principal || liveStanding != agent {
		if err != nil {
			return nil, id, err
		}
		return nil, id, invalid("producer_parent_scope", "DAG run parent authority no longer matches")
	}
	id = seam.WorkProducerIdentity{Kind: producerKind, ResourceID: runID, PrincipalID: seam.OpaqueID(principal), StandingAgentID: seam.OpaqueID(agent), ConversationID: seam.OpaqueID(conv)}
	validator := func(ctx context.Context, w *ledger.WriteTx, got seam.WorkProducerIdentity, rev int64) error {
		if rev != producerRevision || got != id {
			return invalid("producer_revision", "DAG producer revision is immutable")
		}
		var p, a, c, d, savedJSON, livePrincipal, liveStanding string
		if err := w.QueryRow(ctx, "SELECT principal_id,parent_standing_agent_id,parent_conversation_id,definition_digest,definition_json FROM dag_runs WHERE run_id=?", string(runID)).Scan(&p, &a, &c, &d, &savedJSON); err != nil {
			return err
		}
		if rawDigest([]byte(savedJSON)) != d || d != def || p != string(got.PrincipalID) || a != string(got.StandingAgentID) || c != string(got.ConversationID) {
			return invalid("producer_identity", "DAG run producer identity changed")
		}
		if err := w.QueryRow(ctx, "SELECT p.principal_id,c.standing_agent_id FROM conversation_principals p JOIN conversations c ON c.conversation_id=? WHERE p.singleton=1", c).Scan(&livePrincipal, &liveStanding); err != nil {
			return err
		}
		if livePrincipal != p || liveStanding != a {
			return invalid("producer_parent_scope", "DAG run parent authority no longer matches")
		}
		return nil
	}
	if lifetime == nil {
		lifetime = s.lifetime
	}
	p, err := s.conversations.NewWorkProducer(lifetime, id, validator)
	return p, id, err
}

func (s *Store) storeCommand(ctx context.Context, tx *ledger.WriteTx, principal seam.OpaqueID, command seam.OpaqueID, d string, m seam.DAGMutation) error {
	b, _ := json.Marshal(m)
	_, err := tx.Exec(ctx, "INSERT INTO dag_commands(command_id,principal_id,request_digest,mutation_json,created_at) VALUES(?,?,?,?,?)", string(command), string(principal), d, string(b), now())
	return err
}

func scanMutation(raw string) (seam.DAGMutation, error) {
	var m seam.DAGMutation
	if err := json.Unmarshal([]byte(raw), &m); err != nil {
		return m, err
	}
	return m, nil
}

var _ seam.DAGControl = (*Store)(nil)

func sqlNoRows(err error) bool { return errors.Is(err, sql.ErrNoRows) }
