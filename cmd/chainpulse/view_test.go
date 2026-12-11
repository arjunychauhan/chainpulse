package main

import (
	"bytes"
	"context"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/arjunychauhan/chainpulse/internal/config"
)

var ansiCode = regexp.MustCompile(`\x1b\[[0-9]*[A-Za-z]`)

func stripANSI(s string) string {
	return ansiCode.ReplaceAllString(s, "")
}

// lastFrame returns the text of the last frame a liveScreen drew.
func lastFrame(out string) string {
	frames := strings.Split(out, ansiClearDown)
	if len(frames) < 2 {
		return ""
	}

	frame := frames[len(frames)-2]
	return strings.TrimPrefix(stripANSI(frame), "\r")
}

func TestLiveScreen_RedrawsInPlace(t *testing.T) {
	var out bytes.Buffer
	screen := &liveScreen{w: &out}

	screen.draw("a\nb\n")
	if want := "a\x1b[K\nb\x1b[K\n\x1b[J"; out.String() != want {
		t.Fatalf("first frame = %q, want %q", out.String(), want)
	}

	out.Reset()
	screen.draw("c\n")
	if want := "\x1b[2A\rc\x1b[K\n\x1b[J"; out.String() != want {
		t.Fatalf("second frame = %q, want %q", out.String(), want)
	}

	out.Reset()
	screen.draw("d\ne\nf")
	if want := "\x1b[1A\rd\x1b[K\ne\x1b[K\nf\x1b[K\n\x1b[J"; out.String() != want {
		t.Fatalf("third frame = %q, want %q", out.String(), want)
	}
}

func TestWatch_LiveRedrawsOneTable(t *testing.T) {
	f := newFakeWatch(t, map[int]map[string]uint64{
		1: {"eth-a": 100, "eth-b": 100},
		2: {"eth-a": 110, "eth-b": 101},
		3: {"eth-a": 120},
	})

	w := f.watcher()
	w.live = true

	path := watchConfig(t)

	var stdout, stderr bytes.Buffer
	err := w.run(context.Background(), watchOptions{
		checkOptions: checkOptions{configPath: path, output: outputTable},
		interval:     30 * time.Second,
		count:        3,
	}, &stdout, &stderr)

	if err == nil {
		t.Fatal("expected errUnhealthy after a failed last round")
	}

	out := stdout.String()

	// Every frame after the first moves the cursor back over the last one.
	// Each round draws twice: "checking", then results.
	if got := strings.Count(out, ansiClearDown); got != 6 {
		t.Errorf("expected 6 frames, got %d", got)
	}
	if got := len(regexp.MustCompile(`\x1b\[\d+A\r`).FindAllString(out, -1)); got != 5 {
		t.Errorf("expected 5 redraws, got %d", got)
	}

	assertNotContains(t, out, "=== Round", "\x1b[32m")

	want := "" +
		"ChainPulse watch  " + path + "  every 30s  (Ctrl+C to stop)\n" +
		"Round 3 at 10:01:00  |  next round at 10:01:30\n" +
		"\n" +
		"RPC    STATUS   CHAIN  BLOCK  LAG  LATENCY\n" +
		"eth-a  HEALTHY  1      120    0    0s\n" +
		"eth-b  FAILED   -      -      -    -\n" +
		"Errors:\n" +
		"  eth-b: connection failed\n" +
		"\n" +
		"Summary: 1 healthy, 0 lagging, 1 failed\n" +
		"\n" +
		"Recent changes:\n" +
		"  10:00:30  round 2  eth-b: HEALTHY -> LAGGING\n" +
		"  10:01:00  round 3  eth-b: LAGGING -> FAILED\n"

	if got := lastFrame(out); got != want {
		t.Errorf("last frame mismatch\ngot:\n%s\nwant:\n%s", got, want)
	}
}

func TestWatch_LiveFirstFrameShowsChecking(t *testing.T) {
	f := newFakeWatch(t, map[int]map[string]uint64{1: {"No name": 1}})

	w := f.watcher()
	w.live = true

	var stdout, stderr bytes.Buffer
	_ = w.run(context.Background(), watchOptions{
		checkOptions: checkOptions{rpcURL: "https://secret-key.example.com", timeout: time.Second, output: outputTable},
		interval:     time.Minute,
		count:        1,
	}, &stdout, &stderr)

	first := stripANSI(strings.Split(stdout.String(), ansiClearDown)[0])
	assertContains(t, first,
		"ChainPulse watch  --rpc  every 1m0s",
		"checking round 1...",
		"Checking 1 RPC(s)...",
	)

	// The URL can hold an API key.
	assertNotContains(t, stdout.String(), "secret-key")
}

func TestWatch_LiveStoppedKeepsLastResults(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	f := newFakeWatch(t, map[int]map[string]uint64{1: {"eth-a": 100, "eth-b": 100}})
	f.onWait = cancel

	w := f.watcher()
	w.live = true

	var stdout, stderr bytes.Buffer
	err := w.run(ctx, watchOptions{
		checkOptions: checkOptions{configPath: watchConfig(t), output: outputTable},
		interval:     time.Minute,
	}, &stdout, &stderr)

	if err != nil {
		t.Fatalf("expected no error after a healthy round, got %v", err)
	}

	assertContains(t, lastFrame(stdout.String()),
		"Round 1 at 10:00:00  |  stopped",
		"eth-a  HEALTHY",
	)
	assertContains(t, stderr.String(), "Stopped.")
}

func TestWatch_LiveIgnoredForListOutput(t *testing.T) {
	f := newFakeWatch(t, map[int]map[string]uint64{1: {"eth-a": 100, "eth-b": 100}})

	w := f.watcher()
	w.live = true

	var stdout, stderr bytes.Buffer
	_ = w.run(context.Background(), watchOptions{
		checkOptions: checkOptions{configPath: watchConfig(t), output: outputList},
		interval:     time.Minute,
		count:        1,
	}, &stdout, &stderr)

	assertContains(t, stdout.String(), "=== Round 1 ", "Block Number:  100")
	assertNotContains(t, stdout.String(), "\x1b[")
}

func TestLiveView_KeepsRecentChanges(t *testing.T) {
	plan := checkPlan{
		rpcs:    []config.RPCConfig{{Name: "rpc", URL: "https://rpc.example.com"}},
		timeout: time.Second,
		single:  true,
	}

	var out bytes.Buffer
	view := newLiveView(&out, plan, "--rpc", time.Second, false)

	for round := 1; round <= 15; round++ {
		status := StatusHealthy
		if round%2 == 0 {
			status = StatusFailed
		}

		view.show(round, watchTestStart.Add(time.Duration(round)*time.Second), roundReport{
			results:  []*RPCResult{{Success: &SuccessResult{}}},
			lags:     []*LagResult{nil},
			statuses: []RPCStatus{status},
		})
	}

	if len(view.changes) != maxRecentChanges {
		t.Fatalf("kept %d changes, want %d", len(view.changes), maxRecentChanges)
	}

	if !strings.Contains(view.changes[0], "round 6 ") || !strings.Contains(view.changes[9], "round 15 ") {
		t.Errorf("expected changes from rounds 6 to 15, got %q ... %q", view.changes[0], view.changes[9])
	}
}

func TestPrintTable_ColorKeepsAlignment(t *testing.T) {
	plan, report := mixedRound(t)

	var plain, colored bytes.Buffer
	printTable(&plain, plan, report, false)
	printTable(&colored, plan, report, true)

	assertContains(t, colored.String(),
		ansiGreen+"HEALTHY"+ansiReset,
		ansiYellow+"LAGGING"+ansiReset,
		ansiRed+"FAILED"+ansiReset,
	)

	// Without the codes, the colored table matches the plain one,
	// so the columns line up on screen.
	if got := stripANSI(colored.String()); got != plain.String() {
		t.Errorf("colored table misaligned\ngot:\n%s\nwant:\n%s", got, plain.String())
	}
}
