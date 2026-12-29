package docker

import (
	"context"
	"io"

	dockercli "github.com/jpease/emu/internal/docker"
	"github.com/jpease/emu/internal/driver"
	"github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/sys"
	"github.com/jpease/emu/internal/wsscript"
)

// Diff is driver.Driver's, run in the session's own container.
func (Driver) Diff(ctx context.Context, job driver.DiffJob) (driver.Diff, error) {
	if err := dockercli.NeedDocker(ctx); err != nil {
		return driver.Diff{}, err
	}
	out, err := sys.OutputCmd(ctx, dockercli.Docker(diffPsArgs(job.Slug)...))
	if err != nil {
		return driver.Diff{}, sys.Errorf("cannot list running sessions: %v", err)
	}
	names := parseNames(string(out))
	if len(names) == 0 {
		return driver.Diff{}, driver.ErrNoSession
	}
	return driver.ReadDiff(ctx, func(ctx context.Context, stdout io.Writer) error {
		cmd := dockercli.DockerContext(ctx, diffArgs(names[0], job)...)
		errw := &sys.LineSanitizer{W: sys.Stderr()}
		defer errw.Flush()
		cmd.Stdout, cmd.Stderr = stdout, errw
		return sys.RunCmd(ctx, cmd)
	}, sys.StatusOf)
}

// diffPsArgs lists slug's running session containers. A verify run's container carries the slug too, and no session.
func diffPsArgs(slug repo.Slug) []string {
	return listArgs("{{.Names}}", "ps", "--filter", "label="+slugLabel(slug), "--filter", "label="+sessionLabel)
}

// diffArgs is the docker exec of the diff in container name: without a shell startup file and without the session's
// environment, which holds policy variables and git settings. docker exec keeps the container's own hardening.
func diffArgs(name string, job driver.DiffJob) []string {
	a := []string{"exec", "--user", "1000:1000", "--workdir", "/", name, "/usr/bin/env", "-i", "HOME=/tmp",
		"PATH=/usr/local/bin:/usr/bin:/bin", "LANG=C.UTF-8", "/bin/bash", "--noprofile", "--norc", "-c", wsscript.DiffScript, "emu"}
	return append(a, job.Args()...)
}
