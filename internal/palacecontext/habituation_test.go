package palacecontext

import (
	"slices"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/palace"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// A memory shown for one topic is held back on the same topic within the
// window and shown again for a new topic (whiff contract 3).
func TestTopicHabituationHoldsRepeatsButNotNewTopics(t *testing.T) {
	h := &topicHabituation{}
	now := time.Now()
	first := promptTopic("take a harness screenshot of the artifacts panel")
	h.record("chat:a", first, []palace.WhiffRenderedHit{{Database: "prime", MemoryID: 412}}, 20*time.Minute, now)
	if !h.recent("chat:a", promptTopic("the artifacts panel harness screenshot again please"), "prime", 412, 20*time.Minute, now.Add(time.Minute)) {
		t.Fatal("same-topic repeat inside the window was not held back")
	}
	if h.recent("chat:a", promptTopic("why did the restart into the new build fail"), "prime", 412, 20*time.Minute, now.Add(time.Minute)) {
		t.Fatal("a new topic was suppressed")
	}
	if h.recent("chat:b", first, "prime", 412, 20*time.Minute, now.Add(time.Minute)) {
		t.Fatal("habituation leaked across conversations")
	}
	if h.recent("chat:a", first, "prime", 412, 20*time.Minute, now.Add(21*time.Minute)) {
		t.Fatal("habituation outlived its window")
	}
}

// Function words are not topic and three-letter ids are (whiffs round 2,
// item 3: round 1 counted 'what about' as the shared topic of these two).
func TestPromptTopicIgnoresFunctionWordsKeepsShortIDs(t *testing.T) {
	if sameTopic(promptTopic("what about xcom permadeath?"), promptTopic("what about Fortune's Weave tonight?")) {
		t.Fatal("two prompts sharing only 'what about' counted as one topic")
	}
	if _, ok := promptTopic("is WSL broken again?")["wsl"]; !ok {
		t.Fatal("three-letter id WSL was dropped from the topic")
	}
}

// The whiff searches every routed role; sessions and handoff go to the
// low-budget list (gormlin_bugs:532).
func TestWhiffRequestCoversEveryRoutedRole(t *testing.T) {
	req := whiffRequestFor(seam.PalaceBootstrapScope{Personal: "prime", About: "jeff", Project: "gormlin",
		Shared: "gormlin", Sessions: "prime_sessions", Handoff: "prime_handoff"}, "prime", "prime")
	if !slices.Equal(req.Primary, []string{"prime", "jeff", "gormlin"}) ||
		!slices.Equal(req.Secondary, []string{"prime_sessions", "prime_handoff"}) || req.Profile != "prime" {
		t.Fatalf("whiff scope = %+v", req)
	}
	fallback := whiffRequestFor(seam.PalaceBootstrapScope{}, "solo", "")
	if !slices.Equal(fallback.Primary, []string{"solo"}) || len(fallback.Secondary) != 0 {
		t.Fatalf("unrouted turn scope = %+v", fallback)
	}
}
