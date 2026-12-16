package imageext

import (
	"slices"
	"strings"
	"testing"
)

// A build VM's slot opens exactly the registries a build pulls from: stages, scratch and the local base pull nothing,
// ${ARG}s resolve from defaults and build arguments, and COPY --from images count.
func TestFromRegistries(t *testing.T) {
	for _, tc := range []struct {
		name, text string
		args       map[string]string
		base       string
		want       []string
		bad        bool
	}{
		{name: "defaults and stages", text: `ARG GO_IMAGE=golang:1@sha256:aa
ARG UV_IMAGE=ghcr.io/astral-sh/uv:0@sha256:bb
FROM ${GO_IMAGE} AS go
FROM $UV_IMAGE AS uv
FROM go
COPY --from=uv /uv /uv
COPY --from=0 /x /x
FROM scratch`, want: []string{"docker.io", "ghcr.io"}},
		{name: "extension on the base", text: `ARG BASE
ARG TOOL
FROM ${TOOL} AS tool
FROM ${BASE}
COPY --from=quay.io:443/org/img@sha256:cc /a /a
RUN --mount=type=bind,from=tool,target=/t true`,
			args: map[string]string{BaseArg: "emu:latest", "TOOL": "localhost/tool@sha256:dd"}, base: "emu:latest",
			want: []string{"localhost", "quay.io:443"}},
		{name: "build argument wins", text: "ARG IMG=a.example/x\nFROM ${IMG}", args: map[string]string{"IMG": "b.example/y"},
			want: []string{"b.example"}},
		{name: "unknown argument", text: "FROM ${NOPE}", bad: true},
	} {
		got, err := FromRegistries(tc.text, tc.args, tc.base)
		if tc.bad {
			if err == nil {
				t.Errorf("%s: got %v, want an error", tc.name, got)
			}
			continue
		}
		if err != nil || !slices.Equal(got, tc.want) {
			t.Errorf("%s: got %v, %v; want %v", tc.name, got, err, tc.want)
		}
	}
}

// An extension may declare the registry settings a build VM passes without a default.
func TestCheckDockerfileAcceptsPassedArgs(t *testing.T) {
	text := "ARG BASE\nFROM ${BASE}\nARG " + strings.Join(PassedArgs, " ") + "\nRUN true\n"
	if err := CheckDockerfile("Dockerfile", text, nil); err != nil {
		t.Error(err)
	}
}
