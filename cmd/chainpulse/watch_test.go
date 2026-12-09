package main

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"
)

var watchTestStart = time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)

// fakeWatch drives a watcher through scripted rounds without real delays.
type fakeWatch struct {
	t *testing.T

	mu    sync.Mutex
	clock time.Time
	round int
	waits []time.Duration

	// blocks maps each round (from 1) to each RPC's block number. An RPC
	// missing from a round fails.
	blocks map[int]map[string]uint64

	// roundTime is how far the clock moves while a round runs.
	roundTime time.Duration

	// onWait, if set, runs at the start of every wait.
	onWait func()
}

func newFakeWatch(t *testing.T, blocks map[int]map[string]uint64) *fakeWatch {
	return &fakeWatch{t: t, clock: watchTestStart, round: 1, blocks: blocks}
}

func (f *fakeWatch) watcher() watcher {
	return watcher{
		checkRPC: f.check,
		now: func() time.Time {
			f.mu.Lock()
			defer f.mu.Unlock()
			return f.clock
		},
		wait: func(ctx context.Context, d time.Duration) error {
			if f.onWait != nil {
				f.onWait()
			}

			f.mu.Lock()
			defer f.mu.Unlock()

			if err := ctx.Err(); err != nil {
				return err
			}

			f.waits = append(f.waits, d)
			f.clock = f.clock.Add(d)
			f.round++

			return nil
		},
	}
}

func (f *fakeWatch) check(ctx context.Context, rpcURL string, timeout time.Duration, name string) (*SuccessResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	f.clock = f.clock.Add(f.roundTime)

	block, ok := f.blocks[f.round][name]
	if !ok {
		return nil, errors.New("connection failed")
	}

	return &SuccessResult{RPCName: name, ChainID: 1, BlockNumber: block}, nil
}

func watchConfig(t *testing.T) string {
	return writeTestConfig(t, `
timeout: 5s
block_lag_threshold: 3
rpcs:
  - name: eth-a
    url: https://eth-a.example.com
  - name: eth-b
    url: https://eth-b.example.com
`)
}

func runWatch(t *testing.T, f *fakeWatch, ctx context.Context, opts watchOptions) (error, string, string) {
	t.Helper()

	var stdout, stderr bytes.Buffer
	err := f.watcher().run(ctx, opts, &stdout, &stderr)

	return err, stdout.String(), stderr.String()
}

func TestWatch_RunsCountRounds(t *testing.T) {
	f := newFakeWatch(t, map[int]map[string]uint64{
		1: {"eth-a": 100, "eth-b": 99},
		2: {"eth-a": 101, "eth-b": 101},
		3: {"eth-a": 102, "eth-b": 100},
	})

	err, stdout, stderr := runWatch(t, f, context.Background(), watchOptions{
		checkOptions: checkOptions{configPath: watchConfig(t)},
		interval:     30 * time.Second,
		count:        3,
	})

	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}

	assertContains(t, stdout,
		"=== Round 1 at 2026-12-09T10:00:00Z ===",
		"=== Round 2 at 2026-12-09T10:00:30Z ===",
		"=== Round 3 at 2026-12-09T10:01:00Z ===",
		"Summary: 2 healthy, 0 lagging, 0 failed",
		"Block Number:  102",
	)
	assertNotContains(t, stdout, "Round 4", "Changes:")

	if got := strings.Count(stdout, "Summary:"); got != 3 {
		t.Errorf("expected 3 summaries, got %d", got)
	}

	if len(f.waits) != 2 {
		t.Fatalf("expected 2 waits between 3 rounds, got %d", len(f.waits))
	}

	for i, d := range f.waits {
		if d != 30*time.Second {
			t.Errorf("wait %d = %v, want 30s", i, d)
		}
	}

	if stderr != "" {
		t.Errorf("expected empty stderr, got %q", stderr)
	}
}

func TestWatch_ReportsStatusChanges(t *testing.T) {
	f := newFakeWatch(t, map[int]map[string]uint64{
		1: {"eth-a": 100, "eth-b": 100},
		2: {"eth-a": 110, "eth-b": 101},
		3: {"eth-a": 120},
		4: {"eth-a": 130, "eth-b": 130},
	})

	err, stdout, _ := runWatch(t, f, context.Background(), watchOptions{
		checkOptions: checkOptions{configPath: watchConfig(t)},
		interval:     time.Minute,
		count:        4,
	})

	if err != nil {
		t.Fatalf("expected no error after a healthy last round, got %v", err)
	}

	rounds := strings.Split(stdout, "=== Round ")[1:]
	if len(rounds) != 4 {
		t.Fatalf("expected 4 rounds, got %d:\n%s", len(rounds), stdout)
	}

	assertNotContains(t, rounds[0], "Changes:")

	assertContains(t, rounds[1],
		"Summary: 1 healthy, 1 lagging, 0 failed",
		"Changes:\n  eth-b: HEALTHY -> LAGGING\n",
	)
	assertNotContains(t, rounds[1], "eth-a: ")

	assertContains(t, rounds[2],
		"Summary: 1 healthy, 0 lagging, 1 failed",
		"Changes:\n  eth-b: LAGGING -> FAILED\n",
	)

	assertContains(t, rounds[3],
		"Summary: 2 healthy, 0 lagging, 0 failed",
		"Changes:\n  eth-b: FAILED -> HEALTHY\n",
	)
}

func TestWatch_UnhealthyLastRound(t *testing.T) {
	f := newFakeWatch(t, map[int]map[string]uint64{
		1: {"eth-a": 100, "eth-b": 100},
		2: {"eth-a": 100},
	})

	err, _, _ := runWatch(t, f, context.Background(), watchOptions{
		checkOptions: checkOptions{configPath: watchConfig(t)},
		interval:     time.Minute,
		count:        2,
	})

	if !errors.Is(err, errUnhealthy) {
		t.Fatalf("expected errUnhealthy, got %v", err)
	}
}

func TestWatch_WaitAccountsForRoundTime(t *testing.T) {
	f := newFakeWatch(t, map[int]map[string]uint64{
		1: {"No name": 100},
		2: {"No name": 101},
		3: {"No name": 102},
	})
	f.roundTime = 4 * time.Second

	_, _, _ = runWatch(t, f, context.Background(), watchOptions{
		checkOptions: checkOptions{rpcURL: "https://rpc.example.com", timeout: 10 * time.Second},
		interval:     10 * time.Second,
		count:        3,
	})

	for i, d := range f.waits {
		if d != 6*time.Second {
			t.Errorf("wait %d = %v, want 6s", i, d)
		}
	}

	// A round that overruns the interval is followed by the next at once.
	f = newFakeWatch(t, map[int]map[string]uint64{
		1: {"No name": 100},
		2: {"No name": 101},
	})
	f.roundTime = 15 * time.Second

	_, _, _ = runWatch(t, f, context.Background(), watchOptions{
		checkOptions: checkOptions{rpcURL: "https://rpc.example.com", timeout: 10 * time.Second},
		interval:     10 * time.Second,
		count:        2,
	})

	if len(f.waits) != 1 || f.waits[0] > 0 {
		t.Errorf("expected one wait of at most 0, got %v", f.waits)
	}
}

func TestWatch_SingleRPC(t *testing.T) {
	f := newFakeWatch(t, map[int]map[string]uint64{
		1: {"No name": 100},
		2: {},
	})

	err, stdout, _ := runWatch(t, f, context.Background(), watchOptions{
		checkOptions: checkOptions{rpcURL: "https://rpc.example.com", timeout: 5 * time.Second},
		interval:     time.Second,
		count:        2,
	})

	if !errors.Is(err, errUnhealthy) {
		t.Fatalf("expected errUnhealthy, got %v", err)
	}

	assertContains(t, stdout,
		"Summary: 1 healthy, 0 lagging, 0 failed",
		"Summary: 0 healthy, 0 lagging, 1 failed",
		"Changes:\n  No name: HEALTHY -> FAILED\n",
	)

	// Single-RPC mode has nothing to compare, so it prints no lag.
	assertNotContains(t, stdout, "Lag:")
}

func TestWatch_InterruptedWhileWaiting(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	f := newFakeWatch(t, map[int]map[string]uint64{
		1: {"eth-a": 100, "eth-b": 100},
	})
	f.onWait = cancel

	err, stdout, stderr := runWatch(t, f, ctx, watchOptions{
		checkOptions: checkOptions{configPath: watchConfig(t)},
		interval:     time.Minute,
	})

	if err != nil {
		t.Fatalf("expected no error after a healthy round, got %v", err)
	}

	assertContains(t, stdout, "=== Round 1 ")
	assertNotContains(t, stdout, "=== Round 2 ")
	assertContains(t, stderr, "Stopped.")
}

func TestWatch_InterruptedDuringRound(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	w := watcher{
		checkRPC: func(ctx context.Context, rpcURL string, timeout time.Duration, name string) (*SuccessResult, error) {
			cancel()
			return nil, ctx.Err()
		},
		now:  time.Now,
		wait: sleepContext,
	}

	var stdout, stderr bytes.Buffer
	err := w.run(ctx, watchOptions{
		checkOptions: checkOptions{configPath: watchConfig(t)},
		interval:     time.Minute,
	}, &stdout, &stderr)

	if !errors.Is(err, errInterrupted) {
		t.Fatalf("expected errInterrupted, got %v", err)
	}

	// Requests cancelled by the interrupt are not reported as failures.
	if stdout.String() != "" {
		t.Errorf("expected empty stdout, got %q", stdout.String())
	}

	assertContains(t, stderr.String(), "Stopped.")
}

func TestWatch_InvalidOptions(t *testing.T) {
	tests := []struct {
		name    string
		opts    watchOptions
		wantErr string
	}{
		{
			name:    "interval too short",
			opts:    watchOptions{checkOptions: checkOptions{configPath: "unused.yaml"}, interval: 999 * time.Millisecond},
			wantErr: "--interval must be at least 1s",
		},
		{
			name:    "negative count",
			opts:    watchOptions{checkOptions: checkOptions{configPath: "unused.yaml"}, interval: time.Second, count: -1},
			wantErr: "--count must not be negative",
		},
		{
			name:    "invalid rpc",
			opts:    watchOptions{checkOptions: checkOptions{rpcURL: "localhost:8545", timeout: time.Second}, interval: time.Second},
			wantErr: "--rpc must start with http:// or https://",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w := watcher{checkRPC: noRPCCalls(t), now: time.Now, wait: sleepContext}

			var stdout, stderr bytes.Buffer
			err := w.run(context.Background(), tt.opts, &stdout, &stderr)

			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Fatalf("error = %v, want it to contain %q", err, tt.wantErr)
			}

			if stdout.Len() != 0 {
				t.Errorf("expected empty stdout, got %q", stdout.String())
			}
		})
	}
}

func TestSleepContext(t *testing.T) {
	if err := sleepContext(context.Background(), time.Millisecond); err != nil {
		t.Errorf("expected nil after sleeping, got %v", err)
	}

	if err := sleepContext(context.Background(), -time.Second); err != nil {
		t.Errorf("expected nil for a non-positive duration, got %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	start := time.Now()
	if err := sleepContext(ctx, time.Hour); !errors.Is(err, context.Canceled) {
		t.Errorf("expected context.Canceled, got %v", err)
	}

	if time.Since(start) > time.Second {
		t.Error("sleepContext did not return promptly after cancellation")
	}
}
