package sys

import "context"

// OpenURL opens url in the user's browser: open(1) on macOS.
func OpenURL(url string) error { return CmdContext(context.Background(), "open", url).Run() }
