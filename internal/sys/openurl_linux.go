package sys

import "context"

// OpenURL opens url in the user's browser: xdg-open(1) on Linux, where open is another program (openvt).
func OpenURL(url string) error { return CmdContext(context.Background(), "xdg-open", url).Run() }
