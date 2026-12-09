package sys

// ProcStart is when a process started, in microseconds, as the kernel records it: since the Unix epoch on macOS,
// since boot on Linux (#244). A pid can be reused once its process is gone; a pid with its start time names one
// process, and a later process of the same pid has a later start.
type ProcStart int64
