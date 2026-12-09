package hostprofile

import _ "embed"

// Guide is the host-agent guide: how to delegate with emu's task tools, read results as data, hand work to the
// owner and what never to do. Setup installs it where each tool loads instructions from: claude takes the file in the
// profile directory as an appended system prompt, codex and omp read it as the AGENTS.md of their own profile home
// (which the sandbox write-denies by name).
//
//go:embed host-agent-guide.md
var Guide string

// GuideName is the guide's file name in claude's profile directory.
const GuideName = "host-agent-guide.md"
