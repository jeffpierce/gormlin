package dag

import (
	"bytes"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// The native retry actor's DAG identity is host-stamped and omitted from
// JSON. Preserve it when cloning a live run; retained JSON alone cannot
// reconstruct it after a restart.
func copyNativeRetryHostActors(source, target *runDoc) error {
	if source == nil {
		return nil
	}
	var identities map[*seam.DAGWorkerIdentity]*seam.DAGWorkerIdentity
	for i, task := range source.Tasks {
		if task == nil {
			continue
		}
		if i >= len(target.Tasks) || target.Tasks[i] == nil {
			return fmt.Errorf("native retry host actor clone lost its task")
		}
		for j, attempt := range task.Attempts {
			if attempt == nil || attempt.NativeRetry == nil || attempt.NativeRetry.Recovery == nil {
				continue
			}
			if j >= len(target.Tasks[i].Attempts) || target.Tasks[i].Attempts[j] == nil {
				return fmt.Errorf("native retry host actor clone lost its attempt")
			}
			out := target.Tasks[i].Attempts[j]
			if out.NativeRetry == nil || out.NativeRetry.Recovery == nil {
				return fmt.Errorf("native retry host actor clone lost its receipt")
			}
			out.NativeRetry.Recovery.Actor.Origin.Endpoint = attempt.NativeRetry.Recovery.Actor.Origin.Endpoint
			if attempt.NativeRetry.Recovery.Actor.DAG != nil {
				sourceIdentity := attempt.NativeRetry.Recovery.Actor.DAG
				identity := identities[sourceIdentity]
				if identity == nil {
					var err error
					identity, err = cloneNativeRetryDAGIdentity(sourceIdentity)
					if err != nil {
						return err
					}
					if identities == nil {
						identities = make(map[*seam.DAGWorkerIdentity]*seam.DAGWorkerIdentity)
					}
					identities[sourceIdentity] = identity
				}
				out.NativeRetry.Recovery.Actor.DAG = identity
			}
		}
	}
	return nil
}

func cloneNativeRetryDAGIdentity(source *seam.DAGWorkerIdentity) (*seam.DAGWorkerIdentity, error) {
	copy := *source
	revision, err := cloneNativeRetryRevision(source.ConfigRevision)
	if err != nil {
		return nil, err
	}
	copy.ConfigRevision = revision
	copy.Origin = cloneNativeRetryOrigin(source.Origin)
	return &copy, nil
}

func cloneNativeRetryOrigin(source seam.AcceptedOrigin) seam.AcceptedOrigin {
	copy := source
	if source.InboxOperator != nil {
		value := *source.InboxOperator
		copy.InboxOperator = &value
	}
	if source.Work != nil {
		value := *source.Work
		copy.Work = &value
	}
	return copy
}

func cloneNativeRetryRevision(source seam.ConfigRevision) (seam.ConfigRevision, error) {
	var copy seam.ConfigRevision
	revision, err := source.MarshalJSON()
	if err == nil {
		err = copy.UnmarshalJSON(revision)
	}
	return copy, err
}

func cloneNativeRetryReceipt(source *seam.DAGNativeAbandonRetryReceipt) (*seam.DAGNativeAbandonRetryReceipt, error) {
	if source == nil {
		return nil, nil
	}
	copy := *source
	if source.Recovery == nil {
		return &copy, nil
	}
	recovery := *source.Recovery
	recovery.Call.Arguments = bytes.Clone(source.Recovery.Call.Arguments)
	actor := source.Recovery.Actor
	actor.Origin = cloneNativeRetryOrigin(actor.Origin)
	if actor.Endpoint != nil {
		endpoint := *actor.Endpoint
		actor.Endpoint = &endpoint
	}
	var err error
	actor.ConfigRevision, err = cloneNativeRetryRevision(actor.ConfigRevision)
	if err != nil {
		return nil, err
	}
	if actor.DAG != nil {
		actor.DAG, err = cloneNativeRetryDAGIdentity(actor.DAG)
		if err != nil {
			return nil, err
		}
	}
	recovery.Actor = actor
	copy.Recovery = &recovery
	return &copy, nil
}
