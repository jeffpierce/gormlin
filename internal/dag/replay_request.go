package dag

import (
	"encoding/json"
	"reflect"
	"unicode/utf8"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// The replay identity is the complete original command before route rebasing
// or any target checks. Fields excluded from the public wire are included
// separately because they are host-stamped authority, not optional decoration.
type replayActor struct {
	Actor          seam.LiveControlActor `json:"actor"`
	OriginEndpoint seam.SurfaceEndpoint  `json:"origin_endpoint"`
	DAG            *replayWorker         `json:"dag,omitempty"`
}

type replayWorker struct {
	Worker         seam.DAGWorkerIdentity `json:"worker"`
	OriginEndpoint seam.SurfaceEndpoint   `json:"origin_endpoint"`
}

type replayRecovery struct {
	Actor replayActor   `json:"actor"`
	Call  seam.ToolCall `json:"call"`
}

type replayCreateRequest struct {
	Version  string                `json:"version"`
	Endpoint seam.SurfaceEndpoint  `json:"endpoint"`
	Command  seam.DAGCreateCommand `json:"command"`
	Agent    *replayActor          `json:"agent,omitempty"`
}

type replayControlRequest struct {
	Version   string               `json:"version"`
	Endpoint  seam.SurfaceEndpoint `json:"endpoint"`
	Command   seam.DAGTaskCommand  `json:"command"`
	FromAgent bool                 `json:"from_agent"`
	Actor     *replayActor         `json:"actor,omitempty"`
	Recovery  *replayRecovery      `json:"recovery,omitempty"`
}

func replayActorOf(a seam.LiveControlActor) replayActor {
	out := replayActor{Actor: a, OriginEndpoint: a.Origin.Endpoint}
	if a.DAG != nil {
		out.DAG = &replayWorker{Worker: *a.DAG, OriginEndpoint: a.DAG.Origin.Endpoint}
	}
	return out
}

func canonicalDAGCreateRequest(cmd seam.DAGCreateCommand) ([]byte, error) {
	if !validReplayStrings(reflect.ValueOf(cmd)) {
		return nil, invalid("replay_request_encoding", "The original DAG request contains invalid text.")
	}
	r := replayCreateRequest{Version: "dag_create.v1", Endpoint: cmd.Endpoint, Command: cmd}
	if cmd.Agent != nil {
		actor := replayActorOf(cmd.Agent.Actor)
		r.Agent = &actor
	}
	return marshalReplayRequest(r, 1<<20)
}

func canonicalDAGControlRequest(cmd seam.DAGTaskCommand) ([]byte, error) {
	if !validReplayStrings(reflect.ValueOf(cmd)) {
		return nil, invalid("replay_request_encoding", "The original DAG request contains invalid text.")
	}
	r := replayControlRequest{Version: "dag_control.v1", Endpoint: cmd.Endpoint, Command: cmd, FromAgent: cmd.FromAgent}
	if cmd.Actor != nil {
		actor := replayActorOf(*cmd.Actor)
		r.Actor = &actor
	}
	if cmd.Recovery != nil {
		r.Recovery = &replayRecovery{Actor: replayActorOf(cmd.Recovery.Actor), Call: cmd.Recovery.Call}
	}
	return marshalReplayRequest(r, 64<<10)
}

func marshalReplayRequest(v any, limit int) ([]byte, error) {
	b, err := json.Marshal(v)
	if err != nil {
		return nil, invalid("replay_request_encoding", "The original DAG request cannot be retained exactly.")
	}
	if len(b) > limit {
		return nil, invalid("replay_request_bound", "The original DAG request exceeds its replay limit; no action was started.")
	}
	return b, nil
}

// encoding/json replaces invalid UTF-8 strings. Refuse them instead of
// silently recording a different identity. The command types form an
// acyclic graph of structs, pointers, slices and scalar values.
func validReplayStrings(v reflect.Value) bool {
	switch v.Kind() {
	case reflect.Interface, reflect.Pointer:
		return v.IsNil() || validReplayStrings(v.Elem())
	case reflect.String:
		return utf8.ValidString(v.String())
	case reflect.Struct:
		for i := 0; i < v.NumField(); i++ {
			if v.Type().Field(i).IsExported() && !validReplayStrings(v.Field(i)) {
				return false
			}
		}
	case reflect.Slice, reflect.Array:
		// Raw JSON bytes are validated by encoding/json, not as text fields.
		if v.Type().Elem().Kind() == reflect.Uint8 {
			return true
		}
		for i := 0; i < v.Len(); i++ {
			if !validReplayStrings(v.Index(i)) {
				return false
			}
		}
	case reflect.Map:
		iter := v.MapRange()
		for iter.Next() {
			if !validReplayStrings(iter.Key()) || !validReplayStrings(iter.Value()) {
				return false
			}
		}
	}
	return true
}
