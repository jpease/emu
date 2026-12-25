package sys

import (
	"bytes"
	"os"
	"testing"
)

// A pipe, a file or a buffer gets the words alone: no escape reaches a program or a log.
func TestSayWritesNoColourToAWriterThatIsNotATerminal(t *testing.T) {
	var b bytes.Buffer
	Say(&b, WarnLine, "%s is old\n%s", "x", TryLine("emu reload"))
	Section(&b, "next")
	if want := "warning: x is old\n  try: emu reload\n\n==> next\n"; b.String() != want {
		t.Errorf("said %q, want %q", b.String(), want)
	}
	f, err := os.CreateTemp(t.TempDir(), "out")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	if colourOn(f) {
		t.Error("a file takes colour")
	}
}

// On a terminal only emu's own marks are coloured: the prefix and "try:", never the message.
func TestMessageColoursThePrefixAndTryOnly(t *testing.T) {
	got := message(true, ErrorLine, "no image\n  try: emu build")
	want := "\x1b[1;31merror:\x1b[0m no image\n  \x1b[1mtry:\x1b[0m emu build"
	if got != want {
		t.Errorf("message %q, want %q", got, want)
	}
}
