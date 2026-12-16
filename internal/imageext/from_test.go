package imageext

import (
	"slices"
	"strings"
	"testing"
)

// A build VM takes every image a build pulls from the host's cache: stages, scratch and the local base pull nothing,
// ${ARG}s resolve from defaults and build arguments, COPY --from and RUN --mount images count, and a reference that is
// one ARG alone says which, so a build argument can replace it.
func TestFromImages(t *testing.T) {
	for _, tc := range []struct {
		name, text string
		args       map[string]string
		base       string
		want       []FromImage
		bad        bool
	}{
		{name: "defaults and stages", text: `ARG GO_IMAGE=golang:1@sha256:aa
ARG UV_IMAGE=ghcr.io/astral-sh/uv:0@sha256:bb
FROM ${GO_IMAGE} AS go
FROM $UV_IMAGE AS uv
FROM go
COPY --from=uv /uv /uv
COPY --from=0 /x /x
COPY --from=${GO_IMAGE} /y /y
COPY --from=golang:1@sha256:aa /z /z
FROM scratch`, want: []FromImage{{"golang:1@sha256:aa", "GO_IMAGE"}, {"ghcr.io/astral-sh/uv:0@sha256:bb", "UV_IMAGE"},
			{"golang:1@sha256:aa", ""}}},
		{name: "extension on the base", text: `ARG BASE
ARG TOOL
FROM ${TOOL} AS tool
FROM ${BASE}
COPY --from=quay.io/org/img@sha256:cc /a /a
RUN --mount=type=bind,from=tool,target=/t true`,
			args: map[string]string{BaseArg: "emu:latest", "TOOL": "localhost/tool@sha256:dd"}, base: "emu:latest",
			want: []FromImage{{"localhost/tool@sha256:dd", "TOOL"}, {"quay.io/org/img@sha256:cc", ""}}},
		{name: "build argument wins", text: "ARG IMG=a.example/x\nFROM ${IMG}-slim", args: map[string]string{"IMG": "b.example/y"},
			want: []FromImage{{"b.example/y-slim", ""}}},
		{name: "unknown argument", text: "FROM ${NOPE}", bad: true},
	} {
		got, err := FromImages(tc.text, tc.args, tc.base)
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
