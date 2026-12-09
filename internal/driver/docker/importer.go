package docker

import (
	"github.com/jpease/emu/internal/importer"
	"github.com/jpease/emu/internal/wsscript"
)

// dockerArgs runs exportScript on workspace volume ws, with the job's haves on stdin (containerExport). The bundle
// leaves on the container's stdout and the host writes it under the limit; the container has no writable host mount.
func dockerArgs(j importer.ExportJob, ws, image string) []string {
	args := helperArgs("-i")
	args = append(args, "-v", ws+":/work", image, "bash", "-c", wsscript.ExportScript, "emu")
	return append(args, j.Patterns...)
}
