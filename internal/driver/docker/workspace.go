package docker

import (
	"encoding/json"
	"math"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/jpease/emu/internal/instance"
	"github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/sys"
	"github.com/jpease/emu/internal/workspace"
)

// volumeInfo is the part of `docker volume inspect` that ls, rm and gc use.
type volumeInfo struct {
	Name      string            `json:"Name"`
	CreatedAt string            `json:"CreatedAt"`
	Labels    map[string]string `json:"Labels"`
}

func parseVolumeInspect(out []byte) ([]volumeInfo, error) {
	var vs []volumeInfo
	if err := json.Unmarshal(out, &vs); err != nil {
		return nil, sys.Errorf("unexpected docker volume inspect output: %v", err)
	}
	return vs, nil
}

var dockerSize = regexp.MustCompile(`^([0-9]+(?:\.[0-9]+)?)(B|kB|KB|MB|GB|TB|PB)$`)

// parseDockerSize reads the decimal-unit sizes docker prints ("3.368kB", "1.2GB").
func parseDockerSize(s string) (sys.Size, error) {
	m := dockerSize.FindStringSubmatch(s)
	if m == nil {
		return 0, sys.Errorf("unexpected docker size: %q", s)
	}
	f, err := strconv.ParseFloat(m[1], 64)
	unit := map[string]float64{"B": 1, "kB": 1e3, "KB": 1e3, "MB": 1e6, "GB": 1e9, "TB": 1e12, "PB": 1e15}[m[2]]
	if err != nil || f*unit >= math.MaxInt64 {
		return 0, sys.Errorf("unexpected docker size: %q", s)
	}
	return sys.Size(math.Round(f * unit)), nil
}

// parseVolumeSizes reads `docker system df -v --format '{{json .Volumes}}'`. A volume whose size docker could not
// measure ("N/A") is absent.
func parseVolumeSizes(out []byte) (map[string]sys.Size, error) {
	var vs []struct{ Name, Size string }
	if err := json.Unmarshal(out, &vs); err != nil {
		return nil, sys.Errorf("unexpected docker system df output: %v", err)
	}
	sizes := make(map[string]sys.Size, len(vs))
	for _, v := range vs {
		if n, err := parseDockerSize(v.Size); err == nil {
			sizes[v.Name] = n
		}
	}
	return sizes, nil
}

// volumeSlug is the slug in this instance's workspace or HOME volume name (workspaceVolume, homeVolume).
func volumeSlug(name string) (repo.Slug, bool) {
	for _, prefix := range []string{instance.Object(wsVolumeBase), instance.Object(homeVolumeBase)} {
		if rest, ok := strings.CutPrefix(name, prefix); ok {
			s, err := repo.ParseSlug(rest)
			return s, err == nil
		}
	}
	return repo.Slug{}, false
}

// containerWorkspaces groups volumes into one workspace per slug (emu-ws-<slug> and emu-home-<slug>, either may be
// missing). Volumes named otherwise are returned as other.
func containerWorkspaces(vols []volumeInfo, sizes map[string]sys.Size) (ws []workspace.Info, other []string) {
	bySlug := map[repo.Slug]workspace.Info{}
	for _, v := range vols {
		slug, ok := volumeSlug(v.Name)
		if !ok {
			other = append(other, v.Name)
			continue
		}
		w, seen := bySlug[slug]
		if !seen {
			w = workspace.Info{Kind: workspace.KindContainer, Slug: slug, Sized: true}
		}
		n, measured := sizes[v.Name]
		w.Size += n
		w.Sized = w.Sized && measured
		if repo := v.Labels["emu.repo"]; repo != "" && (w.Repo == "" || v.Name == workspaceVolume(slug)) {
			w.Repo = repo
		}
		if t, err := time.Parse(time.RFC3339Nano, v.CreatedAt); err == nil && t.After(w.LastUsed) {
			w.LastUsed = t
		}
		bySlug[slug] = w
	}
	for _, w := range bySlug {
		ws = append(ws, w)
	}
	workspace.SortWorkspaces(ws)
	sort.Strings(other)
	return ws, other
}
