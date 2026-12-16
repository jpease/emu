package registry

import (
	"archive/tar"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"
	"time"
)

// Tagged is a pulled image and the tag `docker load` gives it.
type Tagged struct {
	Image Image
	Tag   string // name:tag, as `docker tag` takes it
}

// WriteArchive writes ims to w as the tar `docker save` writes and `docker load` reads, from the cache: the OCI layout
// (oci-layout, index.json naming each image's manifest with its tag) beside Docker's manifest.json (each image's
// config, tag and layers), and each blob once under blobs/sha256/. Docker's own image store reads manifest.json and the
// containerd image store index.json, so either loads it. Every blob is checked against its digest again as it is
// read: a cached file that changed is removed and fails the write, so the load fails rather than take it.
func (s Store) WriteArchive(w io.Writer, ims []Tagged) error {
	tw := tar.NewWriter(w)
	type legacy struct {
		Config   string   `json:"Config"`
		RepoTags []string `json:"RepoTags"`
		Layers   []string `json:"Layers"`
	}
	var manifests []any
	var docker []legacy
	written := map[string]bool{}
	for _, t := range ims {
		im := t.Image
		name, tag, err := fullName(t.Tag)
		if err != nil {
			return err
		}
		for _, d := range append([]Descriptor{im.Manifest, im.Config}, im.Layers...) {
			if written[d.Digest] {
				continue
			}
			if err := s.writeBlob(tw, d); err != nil {
				return err
			}
			written[d.Digest] = true
		}
		manifests = append(manifests, map[string]any{"mediaType": im.Manifest.MediaType, "digest": im.Manifest.Digest, "size": im.Manifest.Size,
			"annotations": map[string]string{"io.containerd.image.name": name + ":" + tag, "org.opencontainers.image.ref.name": tag}})
		l := legacy{Config: blobName(im.Config.Digest), RepoTags: []string{t.Tag}}
		for _, d := range im.Layers {
			l.Layers = append(l.Layers, blobName(d.Digest))
		}
		docker = append(docker, l)
	}
	index := map[string]any{"schemaVersion": 2, "mediaType": OCIIndex, "manifests": manifests}
	for _, f := range []struct {
		name string
		v    any
	}{{"oci-layout", map[string]string{"imageLayoutVersion": "1.0.0"}}, {"index.json", index}, {"manifest.json", docker}} {
		b, err := json.Marshal(f.v)
		if err != nil {
			return err
		}
		if err := tw.WriteHeader(fileHeader(f.name, int64(len(b)))); err != nil {
			return err
		}
		if _, err := tw.Write(b); err != nil {
			return err
		}
	}
	return tw.Close()
}

// blobName is a blob's path in the archive.
func blobName(digest string) string { return "blobs/sha256/" + strings.TrimPrefix(digest, "sha256:") }

func fileHeader(name string, size int64) *tar.Header {
	return &tar.Header{Name: name, Mode: 0o644, Size: size, Typeflag: tar.TypeReg, ModTime: time.Unix(0, 0), Format: tar.FormatPAX}
}

// writeBlob copies d from the cache into tw, checking its size and digest as it goes.
func (s Store) writeBlob(tw *tar.Writer, d Descriptor) error {
	p := s.blobPath(d.Digest)
	f, err := os.Open(p)
	if err != nil {
		return fmt.Errorf("the image cache lost %s (pull it again): %w", d.Digest, err)
	}
	defer func() { _ = f.Close() }()
	if err := tw.WriteHeader(fileHeader(blobName(d.Digest), d.Size)); err != nil {
		return err
	}
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(tw, h), io.LimitReader(f, d.Size))
	if err != nil {
		return err
	}
	if got := "sha256:" + hex.EncodeToString(h.Sum(nil)); n != d.Size || got != d.Digest {
		// A pull may have replaced the file meanwhile with a checked copy: only the file read here goes.
		if opened, err := f.Stat(); err == nil {
			if now, err := os.Stat(p); err == nil && os.SameFile(opened, now) {
				_ = os.Remove(p)
			}
		}
		return fmt.Errorf("the image cache's %s changed since it was checked (%d bytes, digest %s); pull again", d.Digest, n, got)
	}
	return nil
}

// fullName splits ref (name[:tag]) into the fully qualified name the containerd image store keys an image by and its
// tag (latest when none): a first component with a dot or a port, or localhost, followed by a slash is a registry
// host; otherwise the name is Docker Hub's, under library/ when it has no slash, as `docker tag` reads it.
func fullName(ref string) (name, tag string, err error) {
	name, tag = ref, "latest"
	if i := strings.LastIndex(ref, ":"); i > strings.LastIndex(ref, "/") {
		name, tag = ref[:i], ref[i+1:]
	}
	if name == "" || tag == "" || strings.ContainsAny(ref, "@ \t\n") {
		return "", "", fmt.Errorf("%q is not an image tag (name[:tag])", ref)
	}
	if first, _, ok := strings.Cut(name, "/"); ok && (strings.ContainsAny(first, ".:") || first == "localhost") {
		return name, tag, nil
	}
	if !strings.Contains(name, "/") {
		name = "library/" + name
	}
	return "docker.io/" + name, tag, nil
}
