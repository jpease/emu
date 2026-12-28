package goproxy

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/iotest"
	"time"

	"github.com/jpease/emu/internal/guide"
)

// gated is a module proxy whose zips are served only once gate closes; it counts the requests that reached it.
func gated(t *testing.T) (*upstream, chan struct{}, *atomic.Int32) {
	t.Helper()
	u := newUpstream(t)
	gate := make(chan struct{})
	var started atomic.Int32
	u.modules.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		started.Add(1)
		<-gate
		_, _ = io.WriteString(w, "zip bytes of "+r.URL.Path)
	})
	return u, gate, &started
}

func tmpFiles(t *testing.T, dir string) []string {
	t.Helper()
	var out []string
	_ = filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err == nil && strings.HasPrefix(d.Name(), tmpPrefix) {
			out = append(out, p)
		}
		return nil
	})
	return out
}

// K parallel requests for one uncached file make one upstream fetch and one temporary file, and all get the file.
func TestParallelMissesShareOneFetch(t *testing.T) {
	u, gate, started := gated(t)
	p, dir, _ := newProxy(t, u)
	const k = 12
	codes := make(chan int, k)
	bodies := make(chan string, k)
	var wg sync.WaitGroup
	for range k {
		wg.Add(1)
		go func() {
			defer wg.Done()
			w := get(t, p, http.MethodGet, "/example.com/m/@v/v1.0.0.mod")
			codes <- w.Code
			bodies <- w.Body.String()
		}()
	}
	for started.Load() == 0 {
		time.Sleep(time.Millisecond)
	}
	time.Sleep(50 * time.Millisecond) // let the others reach the flight
	if got := tmpFiles(t, dir); len(got) > 1 {
		t.Errorf("%d temporary files for one path: %v", len(got), got)
	}
	close(gate)
	wg.Wait()
	close(codes)
	close(bodies)
	for c := range codes {
		if c != http.StatusOK {
			t.Errorf("status %d, want 200", c)
		}
	}
	for b := range bodies {
		if b != "zip bytes of /example.com/m/@v/v1.0.0.mod" {
			t.Errorf("body %q", b)
		}
	}
	if n := started.Load(); n != 1 {
		t.Errorf("upstream fetched %d times, want 1", n)
	}
	if len(p.flights) != 0 {
		t.Errorf("flights left: %d", len(p.flights))
	}
}

// Past maxFills concurrent fills a request is refused with 503 after queueWait, and served once a slot is free.
func TestFillsAreBounded(t *testing.T) {
	u, gate, started := gated(t)
	p, _, _ := newProxy(t, u)
	p.slots = make(chan struct{}, 1)
	p.queueWait = 20 * time.Millisecond
	first := make(chan int, 1)
	go func() { first <- get(t, p, http.MethodGet, "/example.com/a/@v/v1.0.0.mod").Code }()
	for started.Load() == 0 {
		time.Sleep(time.Millisecond)
	}
	if w := get(t, p, http.MethodGet, "/example.com/b/@v/v1.0.0.mod"); w.Code != http.StatusServiceUnavailable {
		t.Errorf("second fill = %d, want 503", w.Code)
	}
	close(gate)
	if c := <-first; c != http.StatusOK {
		t.Errorf("first fill = %d, want 200", c)
	}
	if w := get(t, p, http.MethodGet, "/example.com/b/@v/v1.0.0.mod"); w.Code != http.StatusOK {
		t.Errorf("fill after the slot freed = %d, want 200", w.Code)
	}
}

// The first of the clients waiting for one file leaves while it is queued for a slot: the others go on waiting.
func TestFillSurvivesTheFirstClientLeaving(t *testing.T) {
	u := newUpstream(t)
	p, _, _ := newProxy(t, u)
	p.slots = make(chan struct{}, 1)
	p.slots <- struct{}{}
	p.queueWait = 5 * time.Second
	const path = "/example.com/m/@v/v1.0.0.mod"
	ctx, cancel := context.WithCancel(context.Background())
	first := make(chan struct{})
	go func() {
		defer close(first)
		p.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, path, nil).WithContext(ctx))
	}()
	flights := func() int {
		p.fmu.Lock()
		defer p.fmu.Unlock()
		return len(p.flights)
	}
	for flights() == 0 {
		time.Sleep(time.Millisecond)
	}
	second := make(chan int, 1)
	go func() { second <- get(t, p, http.MethodGet, path).Code }()
	time.Sleep(30 * time.Millisecond) // the second joins the flight
	cancel()
	time.Sleep(30 * time.Millisecond) // the first's departure takes effect, while no slot is free
	<-p.slots
	if c := <-second; c != http.StatusOK {
		t.Errorf("the client still connected got %d, want 200", c)
	}
	<-first
}

// A request that waits for a slot is served when one frees within queueWait.
func TestFillQueuesForASlot(t *testing.T) {
	u := newUpstream(t)
	p, _, _ := newProxy(t, u)
	p.slots = make(chan struct{}, 1)
	p.slots <- struct{}{}
	p.queueWait = 5 * time.Second
	go func() { time.Sleep(30 * time.Millisecond); <-p.slots }()
	if w := get(t, p, http.MethodGet, "/example.com/m/@v/v1.0.0.mod"); w.Code != http.StatusOK {
		t.Errorf("queued fill = %d, want 200", w.Code)
	}
}

// Downloads in progress count against the cap: cached bytes plus temporary bytes never pass it, a download that would
// is refused and its temporary file removed.
func TestStoreCountsTempBytesAgainstCap(t *testing.T) {
	c := newCache(t.TempDir(), 100)
	pa := filepath.Join("a.example", "@v", "v1.0.0.zip")
	pb := filepath.Join("b.example", "@v", "v1.0.0.zip")
	if err := c.store(pa, strings.NewReader(strings.Repeat("x", 150)), 1000); !errors.Is(err, errCacheFull) {
		t.Fatalf("store of 150 bytes under a cap of 100 = %v, want errCacheFull", err)
	}
	if c.has(pa) || len(tmpFiles(t, c.dir)) != 0 || c.inflight != 0 {
		t.Errorf("a refused download left %v, inflight %d", tmpFiles(t, c.dir), c.inflight)
	}

	// 60 bytes downloading leaves no room for another 60, until the first ends.
	if err := c.reserve(60); err != nil {
		t.Fatal(err)
	}
	if err := c.store(pb, strings.NewReader(strings.Repeat("y", 60)), 1000); !errors.Is(err, errCacheFull) {
		t.Errorf("store beside a download in progress = %v, want errCacheFull", err)
	}
	c.release(60, 0)
	if err := c.store(pb, strings.NewReader(strings.Repeat("y", 60)), 1000); err != nil {
		t.Errorf("store after it ended: %v", err)
	}
	if c.inflight != 0 {
		t.Errorf("inflight = %d after every download ended", c.inflight)
	}
}

// A download cut short removes its temporary file and gives back its reservation.
func TestStoreAbortRemovesTemp(t *testing.T) {
	c := newCache(t.TempDir(), DefaultCap)
	p := filepath.Join("example.com", "m", "@v", "v1.0.0.zip")
	cut := io.MultiReader(strings.NewReader("partial"), iotest.ErrReader(errors.New("connection reset")))
	if err := c.store(p, cut, 1000); err == nil {
		t.Fatal("store of a cut body succeeded")
	}
	if c.has(p) || len(tmpFiles(t, c.dir)) != 0 || c.inflight != 0 {
		t.Errorf("left %v, inflight %d", tmpFiles(t, c.dir), c.inflight)
	}
}

// A cached file is pruned to make room for a download in progress.
func TestReservePrunesCachedFiles(t *testing.T) {
	c := newCache(t.TempDir(), 100)
	old := writeAged(t, c.dir, "old.example/m/@v/v1.0.0.zip", 90, time.Hour)
	if err := c.reserve(50); err != nil {
		t.Fatalf("reserve: %v", err)
	}
	if exists(old) {
		t.Error("the cached file was not pruned for the download")
	}
}

// replaceStream matches strings.ReplaceAll wherever the read boundaries fall, and stops at its limit.
func TestReplaceStream(t *testing.T) {
	from, to := "https://registry.npmjs.org/", "http://emu-goproxy:3150/npm/"
	long := strings.Repeat("x", 70<<10) + from + strings.Repeat(from+"y", 3) + strings.Repeat("z", 64<<10-5) + from[:10]
	for name, in := range map[string]string{
		"empty": "", "none": "no match here", "one": from, "edges": from + "a" + from, "long": long,
		"partial at the end": "abc" + from[:len(from)-1],
	} {
		for rname, wrap := range map[string]func(io.Reader) io.Reader{
			"whole": func(r io.Reader) io.Reader { return r }, "bytewise": iotest.OneByteReader, "halves": iotest.HalfReader,
		} {
			var out bytes.Buffer
			n, err := replaceStream(&out, wrap(strings.NewReader(in)), []byte(from), []byte(to), 1<<30)
			if want := strings.ReplaceAll(in, from, to); err != nil || out.String() != want || n != int64(len(in)) {
				t.Errorf("%s/%s: err %v, n %d, out matches %v", name, rname, err, n, out.String() == want)
			}
		}
	}
	var out bytes.Buffer
	if n, err := replaceStream(&out, strings.NewReader(strings.Repeat("a", 1000)), []byte(from), []byte(to), 11); err != nil || n != 11 {
		t.Errorf("limit: n %d, err %v, want 11", n, err)
	}
}

// An index rewrite is bounded by the same slots as a fill, and the rewritten body is served.
func TestIndexRewriteIsBounded(t *testing.T) {
	g := newRegistries(t)
	p := registryProxy(t, g)
	p.slots = make(chan struct{}, 1)
	p.slots <- struct{}{}
	p.queueWait = 10 * time.Millisecond
	if w := getAs(p, http.MethodGet, "/npm/left-pad", ""); w.Code != http.StatusServiceUnavailable {
		t.Errorf("rewrite with no free slot = %d, want 503", w.Code)
	}
	<-p.slots
	w := getAs(p, http.MethodGet, "/npm/left-pad", "")
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "http://emu-goproxy:3150/npm/left-pad/-/") {
		t.Errorf("rewrite = %d %s", w.Code, w.Body)
	}
	if len(p.slots) != 0 {
		t.Error("a rewrite kept its slot")
	}
}

// The session guide tells the agent the registry proxy's slot count and wait; they are these constants.
func TestGuideStatesTheFillBounds(t *testing.T) {
	for _, want := range []string{fmt.Sprintf("up to %d downloads", maxFills), fmt.Sprintf("waits %d s", int(defaultQueueWait/time.Second))} {
		if !strings.Contains(guide.Linux, want) || !strings.Contains(guide.MacOS, want) {
			t.Errorf("a guide lacks %q", want)
		}
	}
}
