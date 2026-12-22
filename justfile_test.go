package emu

import (
	"os/exec"
	"strings"
	"testing"
)

// `just bins` refuses a checkout path with a single quote before it builds anything: its -X value sits in single quotes
// for go's -ldflags parser, which splits on them (#230). The check is a dependency of bins, so it runs before swift.
func TestBinsRefusesCheckoutWithSingleQuote(t *testing.T) {
	if _, err := exec.LookPath("just"); err != nil {
		t.Skip("just is not installed")
	}
	out, err := exec.Command("just", "bins", "/tmp/it's a checkout").CombinedOutput()
	if err == nil || !strings.Contains(string(out), "single quote") {
		t.Errorf("just bins with a quote in the checkout: err = %v, want a refusal naming the single quote:\n%s", err, out)
	}
	out, err = exec.Command("just", "check-checkout", "/tmp/plain path").CombinedOutput()
	if err != nil {
		t.Errorf("check-checkout on a plain path: %v\n%s", err, out)
	}
}
