package message

import (
	"context"
	"fmt"
	"github.com/jeffpierce/gormlin/internal/goalruntime"
	"github.com/jeffpierce/gormlin/internal/goals"
	"github.com/jeffpierce/gormlin/internal/seam"
	"os"
	"syscall"
	"time"
	"unsafe"
)

var counts = syscall.NewLazyDLL("kernel32.dll").NewProc("GetProcessIoCounters")

func readBytes() uint64 {
	var c [6]uint64
	if ok, _, e := counts.Call(^uintptr(0), uintptr(unsafe.Pointer(&c[0]))); ok == 0 {
		panic(e)
	}
	return c[3]
}
func proofID(i int) seam.OpaqueID { return seam.OpaqueID(fmt.Sprintf("%032x", i)) }
func Proof(rt *goalruntime.Runtime, s *goals.Store) {
	<-time.After(181 * time.Second)
	startup := readBytes()
	f, err := os.Create(os.Getenv("GOAL_PROOF"))
	if err != nil {
		panic(err)
	}
	defer f.Close()
	fmt.Fprintln(f, "startup_read_bytes", startup, s.ProofTable())
	ctx := context.Background()
	for i := 1; i <= 2; i++ {
		before := readBytes()
		start := time.Now()
		p, err := rt.ReadGoal(ctx, seam.GoalReadQuery{PrincipalID: "proof", StandingAgentID: seam.StandingAgentID, Projection: seam.GoalReadCurrent, Limit: 25})
		delta := readBytes() - before
		giant := false
		for _, g := range p.Goals {
			giant = giant || g.GoalID == proofID(1)
		}
		fmt.Fprintf(f, "goal_read=%d bytes=%d us=%d goals=%d giant=%t more=%t err=%v\n", i, delta, time.Since(start).Microseconds(), len(p.Goals), giant, p.NextCursor != "", err)
	}
}
