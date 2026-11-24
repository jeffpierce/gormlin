package schedule

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

type inventoryControl struct {
	seam.HeartbeatControl
	readError   error
	deleteError error
	readCalls   int
	updated     seam.HeartbeatScheduleUpdate
	deleted     seam.HeartbeatScheduleDelete
	listCalls   int
}

func (c *inventoryControl) List(_ context.Context, _ seam.SurfaceEndpoint, cursor string, limit int) (seam.HeartbeatSchedulePage, error) {
	c.listCalls++
	start := 0
	if cursor != "" {
		var err error
		start, err = strconv.Atoi(cursor)
		if err != nil {
			return seam.HeartbeatSchedulePage{}, err
		}
	}
	out := seam.HeartbeatSchedulePage{}
	for i := start; i < 205 && len(out.Schedules) < limit; i++ {
		out.Schedules = append(out.Schedules, seam.HeartbeatSchedule{ScheduleID: seam.OpaqueID(fmt.Sprintf("schedule-%03d", i))})
	}
	out.HasMore = start+len(out.Schedules) < 205
	if out.HasMore {
		out.NextCursor = strconv.Itoa(start + len(out.Schedules))
	}
	return out, nil
}
func (c *inventoryControl) Read(_ context.Context, _ seam.SurfaceEndpoint, id seam.OpaqueID) (seam.HeartbeatSchedule, error) {
	c.readCalls++
	if c.readError != nil {
		return seam.HeartbeatSchedule{}, c.readError
	}
	if id != "schedule-204" {
		return seam.HeartbeatSchedule{}, errors.New("not found")
	}
	return seam.HeartbeatSchedule{ScheduleID: id, Revision: 17, StandingAgentID: "owner", IntervalSeconds: 60, Enabled: true, Prompt: seam.TextContent("original")}, nil
}
func (c *inventoryControl) Update(_ context.Context, _ seam.SurfaceEndpoint, cmd seam.HeartbeatScheduleUpdate) (seam.HeartbeatSchedule, error) {
	c.updated = cmd
	return seam.HeartbeatSchedule{ScheduleID: cmd.ScheduleID}, nil
}
func (c *inventoryControl) Delete(_ context.Context, _ seam.SurfaceEndpoint, cmd seam.HeartbeatScheduleDelete) error {
	c.deleted = cmd
	return c.deleteError
}
func TestInventoryScheduleReachability(t *testing.T) {
	ctx := context.Background()
	c := &inventoryControl{}
	handler := Handler(Config{Lifetime: ctx, Control: c})
	cursor := ""
	seen := map[seam.OpaqueID]bool{}
	for {
		raw, _ := json.Marshal(request{Action: "list", Cursor: cursor})
		result, err := handler(ctx, tools.ToolCall{Arguments: raw})
		if err != nil || result.IsError {
			t.Fatalf("list: %v %s", err, result.Content)
		}
		var page struct {
			Schedules []view `json:"schedules"`
			Truncated bool   `json:"truncated"`
			Next      string `json:"next_cursor"`
		}
		if err := json.Unmarshal([]byte(result.Content), &page); err != nil {
			t.Fatal(err)
		}
		for _, row := range page.Schedules {
			if seen[row.ScheduleID] {
				t.Fatal("duplicate")
			}
			seen[row.ScheduleID] = true
		}
		if !page.Truncated {
			break
		}
		if page.Next == "" || page.Next == cursor {
			t.Fatal("bad cursor")
		}
		cursor = page.Next
	}
	if len(seen) != 205 {
		t.Fatalf("reached %d", len(seen))
	}
	calls := c.listCalls
	for _, raw := range []string{`{"action":"update","schedule_id":"schedule-204","enabled":false}`, `{"action":"delete","schedule_id":"schedule-204"}`} {
		result, err := handler(ctx, tools.ToolCall{Arguments: json.RawMessage(raw)})
		if err != nil || result.IsError {
			t.Fatalf("mutation: %v %s", err, result.Content)
		}
	}
	if c.listCalls != calls || c.readCalls != 1 || c.updated.ScheduleID != "schedule-204" || c.deleted.ScheduleID != "schedule-204" ||
		c.updated.Enabled || c.updated.IntervalSeconds != 60 || c.updated.StandingAgentID != "owner" {
		t.Fatalf("wrong edit or delete: reads=%d, update=%+v, delete=%+v", c.readCalls, c.updated, c.deleted)
	}
	c.readError = errors.New("lookup unavailable")
	c.updated = seam.HeartbeatScheduleUpdate{}
	result, _ := handler(ctx, tools.ToolCall{Arguments: json.RawMessage(`{"action":"update","schedule_id":"schedule-204"}`)})
	if !result.IsError || c.updated.ScheduleID != "" {
		t.Fatal("update should refuse a lookup failure")
	}
	c.deleteError = errors.New("delete authority unavailable")
	result, _ = handler(ctx, tools.ToolCall{Arguments: json.RawMessage(`{"action":"delete","schedule_id":"schedule-204"}`)})
	if !result.IsError || result.Content != c.deleteError.Error() || c.readCalls != 2 {
		t.Fatalf("delete must reach its authority without another read: reads=%d response=%+v", c.readCalls, result)
	}
	result, _ = handler(ctx, tools.ToolCall{Arguments: json.RawMessage(`{"action":"list","cursor":"invalid"}`)})
	if !result.IsError {
		t.Fatal("cursor error hidden")
	}
}
