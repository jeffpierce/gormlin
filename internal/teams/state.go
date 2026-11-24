package teams

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Teams state lives in three places. Messages, delivery outcomes and read
// positions are lines of one transcript file per destination
// (transcripts/teams-*.jsonl, appended through the files home). Named channels
// are the settings.json "teams" section. Everything else here (pending wakes,
// the channel revision tokens, accepted-but-unsettled deliveries) is in this
// process and ends with it.

type destKey struct {
	kind    ChannelKind
	target  string
	channel string
}

type activityRec struct {
	seq        int64
	messageID  string
	deliveryID string
	kind       string
}

type readRec struct{ seq, activitySeq int64 }

type dest struct {
	key      destKey
	file     string
	messages []*Message
	activity []activityRec
	reads    map[string]readRec

	admissionWriteErr error // uncertain transcript append, cleared by a cold read
}

type msgRec struct {
	m                    *Message
	dest                 *dest
	ds                   []*Delivery
	routeSelection       *seam.RouteModelIntent
	initialDeliveryCount int
}

const transcriptDir = "transcripts"

func fileFor(key destKey) string {
	enc := func(v string) string { return base64.RawURLEncoding.EncodeToString([]byte(v)) }
	switch key.kind {
	case ChannelAgent:
		return transcriptDir + "/teams-agent-" + enc(key.target) + ".jsonl"
	case ChannelTeam:
		return transcriptDir + "/teams-channel-" + enc(key.channel) + ".jsonl"
	default:
		return transcriptDir + "/teams-broadcast.jsonl"
	}
}

// loadLocked replays every Teams transcript once. It fails at the point of
// cause (and is retried by the next call) rather than starting with a partial
// history.
func (s *Store) loadLocked() error {
	if s.loaded {
		return nil
	}
	files := s.homes.Files
	names, err := files.List(transcriptDir, ".jsonl")
	if err != nil {
		return fmt.Errorf("teams: list transcripts: %w", err)
	}
	s.dests, s.msgs, s.dels, s.replied = map[destKey]*dest{}, map[string]*msgRec{}, map[string]*msgRec{}, map[string]bool{}
	s.commands = map[string]*msgRec{}
	for _, name := range names {
		if !strings.HasPrefix(name, "teams-") {
			continue
		}
		var d *dest
		rel := transcriptDir + "/" + name
		err = files.ReadJSONL(rel, func(raw []byte) error {
			var l transcriptLine
			if e := json.Unmarshal(raw, &l); e != nil {
				return fmt.Errorf("decode line: %w", e)
			}
			if d == nil {
				if l.Kind != lineMessage {
					return fmt.Errorf("first line is %q, not a message", l.Kind)
				}
				d = &dest{key: destKey{l.Channel, l.TargetAgentID, l.ChannelID}, file: rel, reads: map[string]readRec{}}
				s.dests[d.key] = d
			}
			return s.apply(d, l)
		})
		if err != nil {
			s.dests, s.msgs, s.dels, s.commands = nil, nil, nil, nil
			return fmt.Errorf("teams: replay %s: %w", rel, err)
		}
	}
	interrupted := 0
	for _, rec := range s.msgs {
		for _, item := range rec.ds {
			if item.State == DeliveryPending || item.State == DeliveryAccepted {
				item.State, item.Error = DeliveryInterrupted, "interrupted: the process ended before this delivery settled"
				interrupted++
			}
		}
		refreshMessageState(rec)
	}
	s.loaded = true
	s.log.Info("teams.transcripts_loaded", "module", "teams", "destinations", len(s.dests), "messages", len(s.msgs), "interrupted_deliveries", interrupted)
	return nil
}

// destLocked returns the destination, creating it in memory (the file appears
// with its first message).
func (s *Store) destLocked(key destKey) *dest {
	d, ok := s.dests[key]
	if !ok {
		d = &dest{key: key, file: fileFor(key), reads: map[string]readRec{}}
		s.dests[key] = d
	}
	return d
}

// appendLocked writes one line to the destination's transcript, then folds it
// into memory. Nothing changes in memory when the write fails.
func (s *Store) appendLocked(d *dest, l transcriptLine) error {
	if d.admissionWriteErr != nil {
		return d.admissionWriteErr
	}
	if err := s.homes.Files.AppendJSONL(d.file, l); err != nil {
		return fmt.Errorf("teams: append %s line to %s: %w", l.Kind, d.file, err)
	}
	s.dirty = true // the line is on disk: the view moved even if folding it into memory fails
	return s.apply(d, l)
}
