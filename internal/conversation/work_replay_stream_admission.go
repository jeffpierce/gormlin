package conversation

import (
	"context"
	"encoding/json"
	"fmt"
	"os"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func replayAdmissionFields(ctx context.Context, file *os.File, fields map[string]replayJSONSpan, line *transcriptFileLine, wantedOrigin, wantedCommand seam.OpaqueID) error {
	acceptedFields, err := replayFields(ctx, file, fields["accepted"], "command_id")
	if err != nil {
		return err
	}
	var accepted seam.Accepted
	if err = replayField(file, acceptedFields["command_id"], &accepted.CommandID, 64<<10); err != nil {
		return err
	}
	originFields := map[string]replayJSONSpan{}
	if fields["origin"].end > fields["origin"].start {
		originFields, err = replayFields(ctx, file, fields["origin"], "kind", "work")
		if err != nil {
			return err
		}
		line.Origin = &seam.AcceptedOrigin{}
		if err = replayField(file, originFields["kind"], &line.Origin.Kind, 64<<10); err != nil {
			return err
		}
	}
	var originID seam.OpaqueID
	if originFields["work"].end > originFields["work"].start {
		workFields, fieldErr := replayFields(ctx, file, originFields["work"], "work_origin_id")
		if fieldErr != nil {
			return fieldErr
		}
		if err = replayField(file, workFields["work_origin_id"], &originID, 64<<10); err != nil {
			return err
		}
		line.Origin.Work = &seam.AcceptedWorkOrigin{WorkOriginID: originID}
	}
	if fields["work_replay"].end > fields["work_replay"].start {
		workFields, fieldErr := replayFields(ctx, file, fields["work_replay"], "version", "sequence", "command")
		if fieldErr != nil {
			return fieldErr
		}
		commandFields, fieldErr := replayFields(ctx, file, workFields["command"], "command_id", "work_origin_id", "sequence")
		if fieldErr != nil {
			return fieldErr
		}
		var version int
		var sequence, commandSequence uint64
		var storedCommand, storedOrigin seam.OpaqueID
		for _, field := range []struct {
			span replayJSONSpan
			out  any
		}{{workFields["version"], &version}, {workFields["sequence"], &sequence}, {commandFields["sequence"], &commandSequence}, {commandFields["command_id"], &storedCommand}, {commandFields["work_origin_id"], &storedOrigin}} {
			if err = replayField(file, field.span, field.out, 64<<10); err != nil {
				return err
			}
		}
		if version != 1 || sequence != normalizedWorkSequence(commandSequence) || storedCommand != accepted.CommandID || storedOrigin != originID || line.Origin == nil || line.Origin.Kind != "work" {
			return fmt.Errorf("work replay: conflicting retained admission identity")
		}
	}
	if (wantedOrigin != "" && originID == wantedOrigin) || accepted.CommandID == wantedCommand {
		if err = replayField(file, fields["accepted"], &line.Accepted, maxReplaySelectedBytes); err != nil {
			return err
		}
		if err = replayField(file, fields["origin"], &line.Origin, maxReplaySelectedBytes); err != nil {
			return err
		}
		if err = replayField(file, fields["operator_grant"], &line.OperatorGrant, maxReplaySelectedBytes); err != nil {
			return err
		}
		if err = replayField(file, fields["work_replay"], &line.WorkReplay, maxReplaySelectedBytes); err != nil {
			return err
		}
		return nil
	}
	line.Accepted, err = json.Marshal(accepted)
	return err
}
