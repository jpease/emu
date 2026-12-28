package docker

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

// stubDaemon stands in for the daemon and counts the calls it gets.
func stubDaemon(t *testing.T, answer func(args []string) ([]byte, error)) (calls func() int) {
	t.Helper()
	n := 0
	old := ask
	ask = func(_ context.Context, args ...string) ([]byte, error) {
		n++
		return answer(args)
	}
	t.Cleanup(func() { ask = old })
	return func() int { return n }
}

const imageJSON = `{"Id":"sha256:abc","Os":"linux","Architecture":"arm64","Config":{"Labels":{"emu.assets":"d1"}}}`

// Within a start the engine's version and an image's facts are asked once; outside one every call asks.
func TestFactsAskTheDaemonOncePerStart(t *testing.T) {
	calls := stubDaemon(t, func(args []string) ([]byte, error) {
		if args[0] == "version" {
			return []byte("27.1.0\n"), nil
		}
		return []byte(imageJSON + "\n"), nil
	})
	ctx := WithFacts(context.Background())
	for range 3 {
		if v, err := ServerVersion(ctx); err != nil || v != "27.1.0" {
			t.Fatalf("ServerVersion = %q, %v", v, err)
		}
		info, err := InspectImage(ctx, "emu:latest")
		if err != nil || info.ID != "sha256:abc" || info.OS != "linux" || info.Architecture != "arm64" || info.Labels["emu.assets"] != "d1" {
			t.Fatalf("InspectImage = %+v, %v", info, err)
		}
	}
	if n := calls(); n != 2 {
		t.Errorf("%d daemon calls in one start, want 2 (version and image inspect)", n)
	}
	before := calls()
	for range 2 {
		if _, err := ServerVersion(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	if n := calls() - before; n != 2 {
		t.Errorf("%d daemon calls without a start's facts, want 2: a long-lived process must ask each time", n)
	}
}

// The engine's CPU count and memory are asked once per start, together, and an answer that is not a positive count is
// an error, not a count.
func TestEngineCPUsAndMemory(t *testing.T) {
	answer := "8 16766414848\n"
	calls := stubDaemon(t, func(args []string) ([]byte, error) {
		if args[0] != "info" {
			t.Errorf("asked %q", args)
		}
		return []byte(answer), nil
	})
	ctx := WithFacts(context.Background())
	for range 2 {
		if n, err := EngineCPUs(ctx); err != nil || n != 8 {
			t.Fatalf("EngineCPUs = %d, %v", n, err)
		}
		if n, err := EngineMemory(ctx); err != nil || n != 16766414848 {
			t.Fatalf("EngineMemory = %d, %v", n, err)
		}
	}
	if calls() != 1 {
		t.Errorf("%d daemon calls in one start, want 1", calls())
	}
	for _, bad := range []string{"", "0 1", "-2 1", "eight 1", "<no value>", "8", "8 0", "8 -1", "8 lots"} {
		answer = bad
		if n, err := EngineCPUs(context.Background()); err == nil {
			t.Errorf("answer %q: EngineCPUs = %d, want an error", bad, n)
		}
	}
}

// A daemon that did not answer is not remembered as answering: the next call asks again and sees the daemon's state
// then, and the error reaches the caller.
func TestFactsKeepOnlySuccesses(t *testing.T) {
	up := false
	calls := stubDaemon(t, func(args []string) ([]byte, error) {
		if !up {
			return nil, errors.New("daemon down")
		}
		return []byte("27.1.0"), nil
	})
	ctx := WithFacts(context.Background())
	if _, err := ServerVersion(ctx); err == nil {
		t.Fatal("ServerVersion succeeded against a daemon that is down")
	}
	up = true
	if v, err := ServerVersion(ctx); err != nil || v != "27.1.0" {
		t.Errorf("after the daemon came up: %q, %v", v, err)
	}
	if calls() != 2 {
		t.Errorf("%d calls, want 2: the failure must not be cached", calls())
	}
}

// A daemon that never answers is cut off at versionTimeout: ServerVersion returns errNoAnswer and NeedDocker says the
// daemon is hung rather than not running, and neither is remembered as an answer.
func TestServerVersionIsBounded(t *testing.T) {
	old := versionTimeout
	versionTimeout = 50 * time.Millisecond
	t.Cleanup(func() { versionTimeout = old })
	stubDaemon(t, func(args []string) ([]byte, error) { return nil, errors.New("unused") }) // restores ask afterwards
	hang := func(ctx context.Context, args ...string) ([]byte, error) {
		<-ctx.Done() // a docker that never answers: only the context ends it
		return nil, ctx.Err()
	}
	ask = hang
	ctx := WithFacts(context.Background())
	start := time.Now()
	_, err := ServerVersion(ctx)
	if !errors.Is(err, errNoAnswer) {
		t.Fatalf("ServerVersion = %v, want errNoAnswer", err)
	}
	if d := time.Since(start); d > 5*time.Second {
		t.Errorf("ServerVersion took %v against a hung daemon", d)
	}
	if got := errDaemonHung("darwin").Error(); !strings.Contains(got, "did not answer within 50ms") {
		t.Errorf("errDaemonHung = %q", got)
	}
	ask = func(context.Context, ...string) ([]byte, error) { return []byte("27.1.0"), nil }
	if v, err := ServerVersion(ctx); err != nil || v != "27.1.0" {
		t.Errorf("after the daemon answered: %q, %v", v, err)
	}
}
