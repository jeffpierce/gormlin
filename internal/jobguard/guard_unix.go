//go:build unix

package jobguard

import (
	"bufio"
	"fmt"
	"io"
	"strconv"
	"strings"

	"github.com/jeffpierce/gormlin/internal/procgroup"
)

func killGuardGroup(pgid int) error { return procgroup.Kill(pgid) }

// WorkerMain handles the explicit guard subprocess mode. The parent retains
// the only stdin writer; EOF means the host disappeared and groups are killed.
// args are os.Args[1:], as for the other worker modes in cmd/gormlin/cefgate.go.
func WorkerMain(args []string, stdin io.Reader, _ io.Writer, stderr io.Writer) (bool, int) {
	if len(args) == 0 || args[0] != WorkerArg {
		return false, 0
	}
	groups := make(map[int]struct{})
	scanner := bufio.NewScanner(stdin)
	scanner.Buffer(make([]byte, 128), 128)
	for scanner.Scan() {
		fields := strings.Fields(scanner.Text())
		if len(fields) != 2 {
			continue
		}
		pgid, err := strconv.Atoi(fields[1])
		if err != nil || pgid <= 0 {
			continue
		}
		switch fields[0] {
		case "add":
			groups[pgid] = struct{}{}
		case "del":
			delete(groups, pgid)
		}
	}
	if scanner.Err() != nil {
		fmt.Fprintf(stderr, "job guard input ended: %v\n", scanner.Err())
		return true, 1
	}
	for pgid := range groups {
		if err := killGuardGroup(pgid); err != nil {
			fmt.Fprintf(stderr, "host gone; killed pgid=%d cause=%v\n", pgid, err)
		} else {
			fmt.Fprintf(stderr, "host gone; killed pgid=%d result=ok\n", pgid)
		}
	}
	return true, 0
}
