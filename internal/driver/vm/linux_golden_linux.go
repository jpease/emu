package vm

import "os"

// punchHole does nothing on Linux: the file systems leave the ranges a write seeks over unallocated.
func punchHole(*os.File, int64, int64) error { return nil }
