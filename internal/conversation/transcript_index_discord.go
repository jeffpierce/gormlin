package conversation

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"strconv"
	"sync"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const discordIndexPageSize = 128

type discordIndexRef struct {
	Entry, Kind string
	Ordinal     int
	At          time.Time
	Invalid     bool

	Integration, Delivery, Item, Attachment seam.OpaqueID
	Bot, Channel, Thread, Event             string
	Remote                                  []string
}

func discordIndexPage(n int) string { return strconv.Itoa(n / discordIndexPageSize) }

func applyDiscordIndex(p transcriptDeliveryPages, c transcriptIndexCompleteLine) error {
	l := c.Line
	if l.Kind != factKinds || !isDiscordFact(l.Fact) {
		return nil
	}
	ref := discordIndexRef{Entry: l.EntryID, Kind: l.Fact, Ordinal: c.Position.Ordinal, At: l.At}
	ref.extract(l.Value)
	n, err := deliveryPage[int](p.Get(transcriptIndexDiscordSection, ""))
	if err != nil {
		return err
	}
	key := discordIndexPage(n)
	page, err := deliveryPage[[]discordIndexRef](p.Get(transcriptIndexDiscordSection, key))
	if err != nil {
		return err
	}
	if err := writeDeliveryPage(p, transcriptIndexDiscordSection, key, append(page, ref)); err != nil {
		return err
	}
	return writeDeliveryPage(p, transcriptIndexDiscordSection, "", n+1)
}

func (ref *discordIndexRef) extract(value json.RawMessage) {
	var delivery discordDeliveredLine
	var err error
	switch ref.Kind {
	case factDiscordThreadBound:
		var thread discordThreadLine
		err = json.Unmarshal(value, &thread)
		ref.Integration, ref.Bot, ref.Channel = thread.IntegrationID, thread.BotID, thread.DMChannelID
		ref.Thread, ref.Attachment = thread.ThreadID, thread.AttachmentID
	case factDiscordEventAdmitted:
		var event discordEventLine
		err = json.Unmarshal(value, &event)
		ref.Integration, ref.Bot, ref.Channel = event.IntegrationID, event.BotID, event.DMChannelID
		ref.Event, ref.Item = event.EventID, event.ItemID
	case factDiscordDelivered:
		err = json.Unmarshal(value, &delivery)
	case factDiscordDeliveryAttempt:
		var attempt discordAttemptLine
		err = json.Unmarshal(value, &attempt)
		delivery = attempt.discordDeliveredLine
	case factDiscordRerouted:
		var reroute discordRerouteLine
		err = json.Unmarshal(value, &reroute)
		delivery = reroute.discordDeliveredLine
	}
	if delivery.DeliveryID != "" || len(delivery.RemoteMessageIDs) != 0 {
		ref.Integration, ref.Bot, ref.Channel = delivery.IntegrationID, delivery.BotID, delivery.DMChannelID
		ref.Delivery, ref.Attachment, ref.Remote = delivery.DeliveryID, delivery.AttachmentID, delivery.RemoteMessageIDs
	}
	ref.Invalid = err != nil
}

// The first active open freezes the recovery range before live appends.
// The book pointer identifies its incarnation. Neither key uses the
// evictable metadata cache or a path that changes on archive moves.
type discordReplayTarget struct {
	book   *discordMemory
	target retainedInboxTarget
}

type discordIndexReplay struct {
	target discordReplayTarget
	files  *TranscriptFiles
}

var discordRecoveryCuts sync.Map

// This hook records metadata only and must run before enabling appends.
// Draining is deferred to boot or the Discord route, outside transcript locks.
func (f *TranscriptFiles) queueIndexedDiscordReplay(id string, cut transcriptIndexBinding) {
	if f.quiet {
		return
	}
	key := discordReplayTarget{discordState, f.retainedInboxTarget(id)}
	request := discordIndexReplay{target: key, files: f}
	discordLoadedFacts.mu.Lock()
	defer discordLoadedFacts.mu.Unlock()
	if _, loaded := discordRecoveryCuts.LoadOrStore(key, cut); !loaded {
		discordLoadedFacts.indexed = append(discordLoadedFacts.indexed, request)
	}
}

type discordFactIdentity struct {
	target discordReplayTarget
	entry  string
}

var discordIndexReplayState struct {
	mu        sync.Mutex
	applied   map[discordFactIdentity]bool
	completed map[discordReplayTarget]int
}

// Indexed boot recovery and deferred active-open recovery share the same
// per-book fact identities and apply in physical order. A failed fact stays
// unconsumed; a retry skips only the facts that were observed to apply.
func replayIndexedDiscord(ctx context.Context, reader transcriptIndexReader, target discordReplayTarget) (lines int, rebuilt discordRebuilt, err error) {
	discordIndexReplayState.mu.Lock()
	defer discordIndexReplayState.mu.Unlock()
	if discordIndexReplayState.applied == nil {
		discordIndexReplayState.applied = make(map[discordFactIdentity]bool)
		discordIndexReplayState.completed = make(map[discordReplayTarget]int)
	}
	id := target.target.id
	if n, ok := discordIndexReplayState.completed[target]; ok {
		slog.DebugContext(ctx, "conversation discord index replay", "module", "conversation", "conversation_id", id,
			"postings", n, "applied", 0, "deduplicated", n, "cause", "")
		return n, rebuilt, nil
	}
	applied, deduplicated := 0, 0
	_, _, err = readDeliveryIndex(ctx, reader, id, "discord_recovery", transcriptIndexTolerant, func(r *deliveryIndexRead) (struct{}, error) {
		cut := r.pin.Metadata().Binding
		value, _ := discordRecoveryCuts.LoadOrStore(target, cut)
		ceiling := value.(transcriptIndexBinding)
		if cut.LastOrdinal < ceiling.LastOrdinal {
			return struct{}{}, &transcriptIndexError{Cause: transcriptIndexSnapshotChanged}
		}
		if ceiling.LastOrdinal != 0 {
			loc, found, report, err := r.pin.Locate(ctx, ceiling.LastEntryID)
			r.add(report)
			if err != nil {
				return struct{}{}, err
			}
			if !found || loc.Ordinal != ceiling.LastOrdinal || ceiling.Identity.TranscriptID != cut.Identity.TranscriptID {
				return struct{}{}, &transcriptIndexError{Cause: transcriptIndexSnapshotChanged}
			}
		}
		n, err := readDeliveryPage[int](r, transcriptIndexDiscordSection, "")
		if err != nil {
			return struct{}{}, err
		}
		for start := 0; start < n; start += discordIndexPageSize {
			page, err := readDeliveryPage[[]discordIndexRef](r, transcriptIndexDiscordSection, discordIndexPage(start))
			if err != nil {
				return struct{}{}, err
			}
			if len(page) != min(n-start, discordIndexPageSize) {
				return struct{}{}, &transcriptIndexError{Cause: transcriptIndexEvidenceUnreadable}
			}
			for _, ref := range page {
				if ref.Ordinal > ceiling.LastOrdinal {
					return struct{}{}, nil
				}
				lines++
				r.receipt.SelectedEntries++
				key := discordFactIdentity{target, ref.Entry}
				if discordIndexReplayState.applied[key] {
					deduplicated++
					continue
				}
				if ref.Invalid {
					return struct{}{}, &transcriptIndexError{Cause: transcriptIndexEvidenceUnreadable, Err: fmt.Errorf("invalid Discord fact at ordinal %d", ref.Ordinal)}
				}
				line, err := r.line(ref.Entry, ref.Ordinal)
				if err != nil {
					return struct{}{}, err
				}
				if line.Kind != factKinds || line.Fact != ref.Kind || !line.At.Equal(ref.At) {
					return struct{}{}, &transcriptIndexError{Cause: transcriptIndexEvidenceUnreadable}
				}
				done, err := applyDiscordFact(seam.OpaqueID(id), line.Fact, line.At, line.Value)
				rebuilt.add(done)
				if err != nil {
					return struct{}{}, err
				}
				discordIndexReplayState.applied[key] = true
				applied++
			}
		}
		return struct{}{}, nil
	})
	if err == nil {
		discordIndexReplayState.completed[target] = lines
	}
	if !deliveryIndexUnwired(err) {
		slog.DebugContext(ctx, "conversation discord index replay", "module", "conversation",
			"conversation_id", id, "postings", lines, "applied", applied, "deduplicated", deduplicated,
			"cause", string(inboxIndexCause(err)))
	}
	return lines, rebuilt, err
}
