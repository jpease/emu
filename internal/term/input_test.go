package term

import (
	"bufio"
	"io"
	"os"
	"testing"
	"time"
)

// Once stop returns, nothing takes f's input any more: a question emu asks next gets the whole answer.
func TestFeedStops(t *testing.T) {
	f, typed, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close(); _ = typed.Close() }()
	pipe, stop, err := Feed(f)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = pipe.Close() }()
	_, _ = io.WriteString(typed, "to the tool\n")
	child := bufio.NewReader(pipe)
	if got, err := child.ReadString('\n'); err != nil || got != "to the tool\n" {
		t.Fatalf("the child read %q, %v", got, err)
	}
	stop()
	_, _ = io.WriteString(typed, "yes\n")
	if got, err := child.ReadString('\n'); got != "" || err != io.EOF {
		t.Errorf("after stop the child read %q, %v; want its input ended", got, err)
	}
	answer := make(chan string, 1)
	go func() { s, _ := bufio.NewReader(f).ReadString('\n'); answer <- s }()
	select {
	case got := <-answer:
		if got != "yes\n" {
			t.Errorf("the next reader got %q", got)
		}
	case <-time.After(10 * time.Second):
		t.Error("the answer was taken")
	}
}
