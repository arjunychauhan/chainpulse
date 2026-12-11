package main

import (
	"fmt"
	"io"
	"strings"
	"time"
)

// roundView shows the progress of watch.
type roundView interface {
	// checking is called before round starts.
	checking(round int)

	// show is called after a round that started at start completes.
	show(round int, start time.Time, report roundReport)

	// alerted is called after alerts for the round that started at start
	// were sent.
	alerted(start time.Time, results []alertResult)

	// stopped is called when Ctrl+C ends watch.
	stopped()
}

// appendView prints every round below the previous one. It suits logs,
// pipes and --output list.
type appendView struct {
	w      io.Writer
	plan   checkPlan
	format outputFormat
	prev   *roundReport
}

func (v *appendView) checking(int) {}

func (v *appendView) stopped() {}

func (v *appendView) alerted(_ time.Time, results []alertResult) {
	fmt.Fprintf(v.w, "Alert: %s\n", describeAlertResults(results))
}

func (v *appendView) show(round int, start time.Time, report roundReport) {
	if round > 1 {
		fmt.Fprintln(v.w)
	}

	fmt.Fprintf(v.w, "=== Round %d at %s ===\n", round, start.Format(time.RFC3339))
	printRound(v.w, v.plan, report, v.format)
	printSummary(v.w, report)

	if v.prev != nil {
		printChanges(v.w, v.plan, *v.prev, report)
	}

	v.prev = &report
}

// maxRecentChanges is how many status changes liveView keeps on screen.
const maxRecentChanges = 10

// liveView keeps a single table on a terminal and redraws it in place after
// every round. Status changes, which a redraw would otherwise erase, are
// kept in a list of the most recent ones.
type liveView struct {
	screen   *liveScreen
	plan     checkPlan
	source   string
	interval time.Duration

	// color turns on colored statuses.
	color bool

	round   int
	start   time.Time
	report  *roundReport
	changes []string

	// state is shown in the title line, such as "checking round 3".
	state string

	// lastAlert describes the most recent alert, if any.
	lastAlert string
}

func newLiveView(w io.Writer, plan checkPlan, source string, interval time.Duration, color bool) *liveView {
	return &liveView{
		screen:   &liveScreen{w: w},
		plan:     plan,
		source:   source,
		interval: interval,
		color:    color,
	}
}

func (v *liveView) checking(round int) {
	v.state = fmt.Sprintf("checking round %d...", round)
	v.draw()
}

func (v *liveView) show(round int, start time.Time, report roundReport) {
	if v.report != nil {
		for i, rpc := range v.plan.rpcs {
			if v.report.statuses[i] == report.statuses[i] {
				continue
			}

			change := fmt.Sprintf("%s  round %d  %s: %s -> %s",
				start.Format(time.TimeOnly), round, rpc.Name, v.report.statuses[i], report.statuses[i])
			v.changes = append(v.changes, change)
		}

		if extra := len(v.changes) - maxRecentChanges; extra > 0 {
			v.changes = v.changes[extra:]
		}
	}

	v.round = round
	v.start = start
	v.report = &report
	v.state = "next round at " + start.Add(v.interval).Format(time.TimeOnly)
	v.draw()
}

func (v *liveView) alerted(start time.Time, results []alertResult) {
	v.lastAlert = fmt.Sprintf("%s  round %d  %s", start.Format(time.TimeOnly), v.round, describeAlertResults(results))
	v.draw()
}

func (v *liveView) stopped() {
	v.state = "stopped"
	v.draw()
}

func (v *liveView) draw() {
	var b strings.Builder

	fmt.Fprintf(&b, "ChainPulse watch  %s  every %s  (Ctrl+C to stop)\n", v.source, v.interval)

	if v.report == nil {
		fmt.Fprintf(&b, "%s\n\nChecking %d RPC(s)...\n", v.state, len(v.plan.rpcs))
		v.screen.draw(b.String())
		return
	}

	fmt.Fprintf(&b, "Round %d at %s  |  %s\n\n", v.round, v.start.Format(time.TimeOnly), v.state)
	printTable(&b, v.plan, *v.report, v.color)
	fmt.Fprintln(&b)
	printSummary(&b, *v.report)

	if v.lastAlert != "" {
		fmt.Fprintf(&b, "\nLast alert:\n  %s\n", v.lastAlert)
	}

	if len(v.changes) > 0 {
		fmt.Fprintln(&b, "\nRecent changes:")
		for _, change := range v.changes {
			fmt.Fprintf(&b, "  %s\n", change)
		}
	}

	v.screen.draw(b.String())
}

// liveScreen redraws a block of lines in place with ANSI escape codes. It
// moves the cursor back up over the previous frame instead of clearing the
// screen, so earlier terminal output and the final frame stay visible.
type liveScreen struct {
	w     io.Writer
	lines int
}

const (
	ansiClearLine = "\x1b[K" // clear to the end of the line
	ansiClearDown = "\x1b[J" // clear from the cursor to the end of the screen
)

func (s *liveScreen) draw(frame string) {
	var b strings.Builder

	if s.lines > 0 {
		fmt.Fprintf(&b, "\x1b[%dA\r", s.lines)
	}

	lines := strings.Split(strings.TrimSuffix(frame, "\n"), "\n")
	for _, line := range lines {
		b.WriteString(line)
		b.WriteString(ansiClearLine)
		b.WriteString("\n")
	}
	b.WriteString(ansiClearDown)

	s.lines = len(lines)

	// One write per frame keeps the redraw from flickering.
	io.WriteString(s.w, b.String())
}
