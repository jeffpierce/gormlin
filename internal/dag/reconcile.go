package dag

import (
	"context"
	"encoding/json"
	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func (s *Store) Reconcile(ctx context.Context, runID seam.OpaqueID) error {
	producer, _, err := s.OpenWorkProducer(ctx, s.lifetime, runID)
	if err != nil {
		return err
	}
	tx, err := s.ledger.BeginWrite(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	rows, err := tx.Query(ctx, "SELECT a.attempt_id,a.task_id,a.work_origin_id,a.state,a.reason,t.reason,t.current_attempt_id FROM dag_attempts a JOIN dag_tasks t ON t.task_id=a.task_id WHERE a.run_id=? AND a.work_origin_id IS NOT NULL ORDER BY a.ordinal", string(runID))
	if err != nil {
		return err
	}
	type item struct {
		a, t, o                          seam.OpaqueID
		state, attemptReason, taskReason string
		current                          bool
	}
	var items []item
	for rows.Next() {
		var i item
		var a, t, o, state, attemptReason, taskReason, current string
		if err = rows.Scan(&a, &t, &o, &state, &attemptReason, &taskReason, &current); err != nil {
			rows.Close()
			return err
		}
		i = item{a: seam.OpaqueID(a), t: seam.OpaqueID(t), o: seam.OpaqueID(o), state: state, attemptReason: attemptReason, taskReason: taskReason, current: current == a}
		items = append(items, i)
	}
	rows.Close()
	if err = rows.Err(); err != nil {
		return err
	}
	changed := false
	for _, i := range items {
		observations, er := s.qualifiedAttemptObservationsTx(ctx, tx, producer, runID, i.t, i.a)
		if er != nil {
			return er
		}
		latest, er := s.effectiveAttemptTx(ctx, tx, producer, runID, i.t, i.a)
		if er != nil {
			return er
		}
		knownRows, er := tx.Query(ctx, "SELECT result_id FROM dag_results WHERE attempt_id=?", string(i.a))
		if er != nil {
			return er
		}
		known := map[string]bool{}
		for knownRows.Next() {
			var id string
			if er = knownRows.Scan(&id); er != nil {
				knownRows.Close()
				return er
			}
			known[id] = true
		}
		knownRows.Close()
		if er = knownRows.Err(); er != nil {
			return er
		}
		for _, obs := range observations {
			source, _ := json.Marshal(obs.Source)
			if known[string(obs.ResultID)] {
				continue
			}
			var inserted int64
			result, er := tx.Exec(ctx, "INSERT OR IGNORE INTO dag_results(attempt_id,result_id,receipt_id,result_sequence,source_json,outcome,observed_at) VALUES(?,?,?,?,?,?,?)", string(i.a), string(obs.ResultID), string(obs.ReceiptID), obs.ResultSequence, string(source), string(obs.Outcome), obs.SourceObservedAt.UTC().Format("2006-01-02T15:04:05.999999999Z07:00"))
			if er != nil {
				return er
			}
			inserted, er = result.RowsAffected()
			if er != nil {
				return er
			}
			if inserted > 0 {
				known[string(obs.ResultID)] = true
				changed = true
			}
		}
		operation, er := s.invocationOperationTx(ctx, tx, i.o)
		if er != nil {
			return er
		}
		var savedOperation string
		if er = tx.QueryRow(ctx, "SELECT COALESCE(operation_id,'') FROM dag_attempts WHERE attempt_id=?", string(i.a)).Scan(&savedOperation); er != nil {
			return er
		}
		if operation != savedOperation {
			if _, er = tx.Exec(ctx, "UPDATE dag_attempts SET operation_id=? WHERE attempt_id=?", operation, string(i.a)); er != nil {
				return er
			}
			changed = true
		}
		if latest.ResultID != "" {
			state := string(latest.Outcome)
			if state != i.state {
				if _, er = tx.Exec(ctx, "UPDATE dag_attempts SET state=?,reason=? WHERE attempt_id=?", state, resultReason(latest), string(i.a)); er != nil {
					return er
				}
				if i.current {
					if _, er = tx.Exec(ctx, "UPDATE dag_tasks SET state=?,reason=? WHERE task_id=? AND current_attempt_id=?", state, resultReason(latest), string(i.t), string(i.a)); er != nil {
						return er
					}
				}
				if er = s.appendObservedLog(ctx, tx, runID, "attempt_reconciled", string(i.t), string(i.a), resultReason(latest), latest.Outcome); er != nil {
					return er
				}
				changed = true
			}
		} else if i.current {
			var activeHold int
			if er = tx.QueryRow(ctx, "SELECT COUNT(*) FROM dag_holds WHERE attempt_id=? AND state IN('open','ruled','cancel_requested')", string(i.a)).Scan(&activeHold); er != nil {
				return er
			}
			if activeHold > 0 {
				if _, er = tx.Exec(ctx, "UPDATE dag_attempts SET state='held',reason='operator_wait' WHERE attempt_id=? AND state NOT IN('completed','failed','cancelled','interrupted') AND (state<>'held' OR reason<>'operator_wait')", string(i.a)); er != nil {
					return er
				}
				if _, er = tx.Exec(ctx, "UPDATE dag_tasks SET state='held',reason='operator_wait' WHERE task_id=? AND current_attempt_id=? AND state NOT IN('completed','failed','cancelled','interrupted') AND (state<>'held' OR reason<>'operator_wait')", string(i.t), string(i.a)); er != nil {
					return er
				}
				if i.state != "held" || i.attemptReason != "operator_wait" || i.taskReason != "operator_wait" {
					changed = true
				}
				continue
			}
			var invocations int
			if er = tx.QueryRow(ctx, "SELECT COUNT(*) FROM work_invocations WHERE work_origin_id=?", string(i.o)).Scan(&invocations); er != nil {
				return er
			}
			state := "pending"
			if invocations > 0 {
				state = "running"
			}
			if i.attemptReason == "operator_wait" {
				_, er = tx.Exec(ctx, "UPDATE dag_attempts SET state=?,reason='' WHERE attempt_id=? AND (state<>? OR reason='operator_wait')", state, string(i.a), state)
			} else {
				_, er = tx.Exec(ctx, "UPDATE dag_attempts SET state=? WHERE attempt_id=? AND state<>?", state, string(i.a), state)
			}
			if er != nil {
				return er
			}
			if i.taskReason == "operator_wait" {
				_, er = tx.Exec(ctx, "UPDATE dag_tasks SET state=?,reason='' WHERE task_id=? AND current_attempt_id=? AND (state<>? OR reason='operator_wait')", state, string(i.t), string(i.a), state)
			} else {
				_, er = tx.Exec(ctx, "UPDATE dag_tasks SET state=? WHERE task_id=? AND current_attempt_id=? AND state<>?", state, string(i.t), string(i.a), state)
			}
			if er != nil {
				return er
			}
			if i.state != state || i.attemptReason == "operator_wait" || i.taskReason == "operator_wait" {
				changed = true
			}
		}
	}
	holdsChanged, er := s.reconcileWorkerHoldsTx(ctx, tx, producer, runID)
	if er != nil {
		return er
	}
	if holdsChanged {
		changed = true
	}
	readyChanged, er := s.refreshReadyTasks(ctx, tx, runID)
	if er != nil {
		return er
	}
	if readyChanged {
		changed = true
	}
	runStateChanged, er := s.refreshRunState(ctx, tx, runID)
	if er != nil {
		return er
	}
	if runStateChanged {
		changed = true
	}
	if changed {
		if _, err = s.bump(ctx, tx); err != nil {
			return err
		}
		if _, err = tx.Exec(ctx, "UPDATE dag_runs SET revision=revision+1 WHERE run_id=?", string(runID)); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (s *Store) refreshReadyTasks(ctx context.Context, tx *ledger.WriteTx, runID seam.OpaqueID) (bool, error) {
	requested, err := runStopRequested(ctx, tx, runID)
	if err != nil {
		return false, err
	}
	if requested {
		return false, nil
	}
	rows, err := tx.Query(ctx, "SELECT task_id FROM dag_tasks WHERE run_id=? AND state='pending' AND (current_attempt_id IS NULL OR current_attempt_id='')", string(runID))
	if err != nil {
		return false, err
	}
	var ids []seam.OpaqueID
	for rows.Next() {
		var id seam.OpaqueID
		if err = rows.Scan(&id); err != nil {
			rows.Close()
			return false, err
		}
		ids = append(ids, id)
	}
	rows.Close()
	if err = rows.Err(); err != nil {
		return false, err
	}
	changed := false
	for _, id := range ids {
		var total, settled int
		if err = tx.QueryRow(ctx, "SELECT COUNT(*) FROM dag_edges WHERE run_id=? AND child_task_id=?", string(runID), string(id)).Scan(&total); err != nil {
			return false, err
		}
		if err = tx.QueryRow(ctx, "SELECT COUNT(DISTINCT e.parent_task_id) FROM dag_edges e JOIN dag_tasks p ON p.task_id=e.parent_task_id JOIN dag_attempts a ON a.attempt_id=p.current_attempt_id JOIN dag_results r ON r.attempt_id=a.attempt_id AND r.outcome='completed' WHERE e.run_id=? AND e.child_task_id=? AND p.state='completed'", string(runID), string(id)).Scan(&settled); err != nil {
			return false, err
		}
		if total > 0 && total == settled {
			if _, err = tx.Exec(ctx, "UPDATE dag_tasks SET state='ready',reason='' WHERE task_id=? AND state='pending'", string(id)); err != nil {
				return false, err
			}
			if err = s.appendLog(ctx, tx, runID, "task_ready", string(id), "", "dependencies_settled"); err != nil {
				return false, err
			}
			changed = true
		}
	}
	return changed, nil
}

func (s *Store) refreshRunState(ctx context.Context, tx *ledger.WriteTx, runID seam.OpaqueID) (bool, error) {
	var total, done, failed, cancelled, blocked, readyRunning, pendingAttempt int
	if err := tx.QueryRow(ctx, "SELECT COUNT(*) FROM dag_tasks WHERE run_id=?", string(runID)).Scan(&total); err != nil {
		return false, err
	}
	if err := tx.QueryRow(ctx, "SELECT COUNT(*) FROM dag_tasks WHERE run_id=? AND state='completed'", string(runID)).Scan(&done); err != nil {
		return false, err
	}
	if err := tx.QueryRow(ctx, "SELECT COUNT(*) FROM dag_tasks WHERE run_id=? AND state IN('running','ready')", string(runID)).Scan(&readyRunning); err != nil {
		return false, err
	}
	if err := tx.QueryRow(ctx, "SELECT COUNT(*) FROM dag_tasks WHERE run_id=? AND state='pending' AND current_attempt_id IS NOT NULL", string(runID)).Scan(&pendingAttempt); err != nil {
		return false, err
	}
	if err := tx.QueryRow(ctx, "SELECT COUNT(*) FROM dag_tasks WHERE run_id=? AND ((state='pending' AND (current_attempt_id IS NULL OR current_attempt_id='')) OR state IN('held','uncertain'))", string(runID)).Scan(&blocked); err != nil {
		return false, err
	}
	if err := tx.QueryRow(ctx, "SELECT COUNT(*) FROM dag_tasks WHERE run_id=? AND state='failed'", string(runID)).Scan(&failed); err != nil {
		return false, err
	}
	if err := tx.QueryRow(ctx, "SELECT COUNT(*) FROM dag_tasks WHERE run_id=? AND state='cancelled'", string(runID)).Scan(&cancelled); err != nil {
		return false, err
	}
	state := "running"
	if total > 0 && done == total {
		state = "completed"
	} else if total > 0 && done+failed+cancelled == total {
		if failed > 0 {
			state = "failed"
		} else {
			state = "cancelled"
		}
	} else if blocked > 0 && readyRunning == 0 && pendingAttempt == 0 {
		state = "held"
	} else if failed > 0 && readyRunning == 0 && pendingAttempt == 0 && blocked == 0 {
		state = "failed"
	}
	var previous string
	if err := tx.QueryRow(ctx, "SELECT state FROM dag_runs WHERE run_id=?", string(runID)).Scan(&previous); err != nil {
		return false, err
	}
	if previous == state {
		return false, nil
	}
	_, err := tx.Exec(ctx, "UPDATE dag_runs SET state=? WHERE run_id=?", state, string(runID))
	return true, err
}
