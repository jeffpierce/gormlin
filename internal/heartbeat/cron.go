package heartbeat

import (
	"fmt"
	"strconv"
	"strings"
)

// CronShape is the one correct shape, quoted in every rejection.
const CronShape = `a cron expression is 5 space-separated fields "minute hour day-of-month month day-of-week" ` +
	`(minute 0-59, hour 0-23, day-of-month 1-31, month 1-12, day-of-week 0-6 with 0 = Sunday); ` +
	`each field is *, a number, a range a-b, a list a,b,c, or a step */n or a-b/n`

// Cron is a parsed 5-field expression. Fields are bit sets, so a Cron cannot
// hold an out-of-range value. Build one only with ParseCron.
type Cron struct {
	expr    string
	minute  uint64
	hour    uint64
	dom     uint64
	month   uint64
	dow     uint64
	domStar bool // day-of-month field began with '*'
	dowStar bool // day-of-week field began with '*'
}

func (c *Cron) String() string { return c.expr }

type cronField struct {
	name     string
	min, max int
}

var (
	fMinute = cronField{"minute", 0, 59}
	fHour   = cronField{"hour", 0, 23}
	fDom    = cronField{"day-of-month", 1, 31}
	fMonth  = cronField{"month", 1, 12}
	fDow    = cronField{"day-of-week", 0, 6}
)

// ParseCron validates expr once into a Cron. Every failure names the field and
// states the one correct shape.
func ParseCron(expr string) (*Cron, error) {
	fields := strings.Fields(expr)
	if len(fields) != 5 {
		return nil, fmt.Errorf("heartbeat: cron %q has %d fields; %s", expr, len(fields), CronShape)
	}
	c := &Cron{expr: strings.Join(fields, " ")}
	var err error
	specs := []struct {
		f   cronField
		dst *uint64
	}{{fMinute, &c.minute}, {fHour, &c.hour}, {fDom, &c.dom}, {fMonth, &c.month}, {fDow, &c.dow}}
	for i, sp := range specs {
		if *sp.dst, err = parseCronField(fields[i], sp.f); err != nil {
			return nil, fmt.Errorf("heartbeat: cron %q: %w; %s", expr, err, CronShape)
		}
	}
	c.domStar, c.dowStar = strings.HasPrefix(fields[2], "*"), strings.HasPrefix(fields[4], "*")
	return c, nil
}

func parseCronField(s string, f cronField) (uint64, error) {
	var set uint64
	for _, part := range strings.Split(s, ",") {
		lo, hi, step := f.min, f.max, 1
		rng := part
		if i := strings.IndexByte(part, '/'); i >= 0 {
			n, err := strconv.Atoi(part[i+1:])
			if err != nil || n < 1 {
				return 0, fmt.Errorf("%s step %q must be a positive number", f.name, part[i+1:])
			}
			step, rng = n, part[:i]
		}
		switch {
		case rng == "*":
		case strings.Contains(rng, "-"):
			a, b, _ := strings.Cut(rng, "-")
			var err error
			if lo, err = cronNum(a, f); err != nil {
				return 0, err
			}
			if hi, err = cronNum(b, f); err != nil {
				return 0, err
			}
			if lo > hi {
				return 0, fmt.Errorf("%s range %q runs backwards", f.name, rng)
			}
		default:
			n, err := cronNum(rng, f)
			if err != nil {
				return 0, err
			}
			lo = n
			if step == 1 && !strings.Contains(part, "/") {
				hi = n
			}
		}
		for v := lo; v <= hi; v += step {
			set |= 1 << uint(v)
		}
	}
	return set, nil
}

func cronNum(s string, f cronField) (int, error) {
	n, err := strconv.Atoi(s)
	if err != nil || n < f.min || n > f.max {
		return 0, fmt.Errorf("%s value %q must be a number from %d to %d", f.name, s, f.min, f.max)
	}
	return n, nil
}
