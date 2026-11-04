package bridge

import (
	"encoding/json"
	"fmt"
	"hash/fnv"

	"github.com/jeffpierce/gormlin/internal/diag"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// pollingQuery reports whether env is a routine read the page repeats on a
// timer. Its log lines are held until the reply is known (see diag.BeginPoll) so
// an unchanged answer writes nothing. Mutating actions of the same schema (a
// model-choice save) are never polls.
func pollingQuery(env Envelope) bool {
	if env.Kind != KindQuery {
		return false
	}
	switch env.SchemaVersion {
	case seam.SchemaConversationFrames, seam.SchemaNoticeList, seam.SchemaInboxList,
		seam.DAGQuerySchema, seam.SchemaReviewQuery:
		return true
	case seam.SchemaConversationModelChoice:
		var probe struct {
			Action string `json:"action"`
		}
		return json.Unmarshal(env.Payload, &probe) == nil && probe.Action == "read"
	}
	return false
}

// beginPollLog starts holding env's log lines when it is a polling read.
func beginPollLog(env Envelope) {
	if !pollingQuery(env) {
		return
	}
	sum := fnv.New64a()
	_, _ = sum.Write([]byte(env.SchemaVersion))
	_, _ = sum.Write(env.Payload)
	diag.BeginPoll(env.CorrelationID, fmt.Sprintf("%x", sum.Sum64()), env.SchemaVersion)
}

// decidePollLog compares the reply body with the previous reply to the same
// request. A reply that is not an ordinary wire reply leaves the lines held; they
// are released at job.settled.
func decidePollLog(payload any, corr string) {
	out, ok := payload.(outboundPayload)
	if !ok || corr == "" {
		return
	}
	body, err := json.Marshal(out.Inner)
	if err != nil {
		return
	}
	sum := fnv.New64a()
	_, _ = sum.Write(body)
	diag.DecidePoll(corr, sum.Sum64())
}
