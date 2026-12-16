package registry

import (
	"archive/tar"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// The images a macOS host builds itself (D-512) live in the same cache as the pulled ones: their blobs under blobs/,
// and each tag a record under local/ that names its manifest by digest, as a registry's tag would. Import reads them
// from the archive `docker save` writes in the build VM; Local reads one back by its tag, checked as a pull is.

// PullLimit bounds one request of a pull: a layer of several GB on a slow link.
const PullLimit = 2 * time.Hour

// HostStore is the host's image cache, under the host state directory every instance shares.
func HostStore(hostStateDir string) Store {
	return Store{Dir: filepath.Join(hostStateDir, "images"), Client: Client{HTTP: &http.Client{Timeout: PullLimit}}}
}

// localRecord is local/<name>.json: the tag and the digest of the manifest (or index) it names.
type localRecord struct {
	Tag    string `json:"tag"`
	Digest string `json:"digest"`
}

// localRef is the Ref a local image is read by. Its host names no registry: Cached never asks one.
func localRef(tag, digest string) Ref { return Ref{Host: "local", Name: tag, Digest: digest} }

func (s Store) localDir() string { return filepath.Join(s.Dir, "local") }

// localPath is tag's record. The file name is a digest of the tag, which may hold any character a tag may.
func (s Store) localPath(tag string) string {
	sum := sha256.Sum256([]byte(tag))
	return filepath.Join(s.localDir(), hex.EncodeToString(sum[:16])+".json")
}

// Tag records im under tag, replacing what tag named before. Its blobs must be in the cache (Import or Pull).
func (s Store) Tag(tag string, im Image) error {
	if tag == "" || !digestShape.MatchString(im.Ref.Digest) {
		return fmt.Errorf("cannot tag %q as %q", im.Ref.Digest, tag)
	}
	b, err := json.Marshal(localRecord{Tag: tag, Digest: im.Ref.Digest})
	if err != nil {
		return err
	}
	if err := os.MkdirAll(s.localDir(), 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(s.localDir(), ".tag-*")
	if err != nil {
		return err
	}
	if _, err := tmp.Write(append(b, '\n')); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmp.Name())
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmp.Name())
		return err
	}
	return os.Rename(tmp.Name(), s.localPath(tag))
}

// Local is the image tag names, read from the cache and checked as Cached checks a pulled one; fs.ErrNotExist when
// no image has the tag.
func (s Store) Local(tag string) (Image, error) {
	b, err := os.ReadFile(s.localPath(tag))
	if err != nil {
		return Image{}, err
	}
	var rec localRecord
	if err := json.Unmarshal(b, &rec); err != nil || rec.Tag != tag {
		return Image{}, fmt.Errorf("the image cache's record of %s is not one: %s", tag, s.localPath(tag))
	}
	return s.Cached(localRef(tag, rec.Digest))
}

// Untag removes tag's record; its blobs stay until Prune takes them. A tag no image has is no error.
func (s Store) Untag(tag string) error {
	if err := os.Remove(s.localPath(tag)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

// LocalTags are the tags the cache records, sorted by file name.
func (s Store) LocalTags() ([]string, error) {
	entries, err := os.ReadDir(s.localDir())
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	} else if err != nil {
		return nil, err
	}
	var tags []string
	for _, e := range entries {
		if !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		b, err := os.ReadFile(filepath.Join(s.localDir(), e.Name()))
		if err != nil {
			continue
		}
		var rec localRecord
		if json.Unmarshal(b, &rec) == nil && rec.Tag != "" {
			tags = append(tags, rec.Tag)
		}
	}
	return tags, nil
}

// archiveIndex is the part of an archive's index.json Import reads.
type archiveIndex struct {
	Manifests []Descriptor `json:"manifests"`
}

// Import reads an archive as `docker save` writes it (the OCI layout: index.json and blobs/sha256/) from r into the
// cache and returns the images its index names, in order, each for OS/Arch and checked as Cached checks a pull. Every
// blob must match the digest its name gives; one already cached is not written again. Nothing is tagged.
func (s Store) Import(r io.Reader) ([]Image, error) {
	tr := tar.NewReader(r)
	var index []byte
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("the image archive: %w", err)
		}
		if h.Typeflag != tar.TypeReg {
			continue
		}
		switch hexDigest, ok := strings.CutPrefix(h.Name, "blobs/sha256/"); {
		case h.Name == "index.json":
			if index, err = io.ReadAll(io.LimitReader(tr, maxManifest+1)); err != nil {
				return nil, err
			}
		case ok:
			if err := s.importBlob(tr, Descriptor{Digest: "sha256:" + hexDigest, Size: h.Size}); err != nil {
				return nil, err
			}
		}
	}
	var idx archiveIndex
	if len(index) == 0 || len(index) > maxManifest || json.Unmarshal(index, &idx) != nil || len(idx.Manifests) == 0 {
		return nil, errors.New("the image archive holds no index.json naming an image")
	}
	ims := make([]Image, 0, len(idx.Manifests))
	for _, d := range idx.Manifests {
		im, err := s.Cached(localRef("imported", d.Digest))
		if err != nil {
			return nil, fmt.Errorf("the image archive's %s: %w", d.Digest, err)
		}
		ims = append(ims, im)
	}
	return ims, nil
}

// importBlob writes d from r into the cache, unless the cache holds a file of its size already (written only once
// checked), whose copy is skipped.
func (s Store) importBlob(r io.Reader, d Descriptor) error {
	if !digestShape.MatchString(d.Digest) || d.Size < 0 || d.Size > maxLayer {
		return fmt.Errorf("the image archive holds a blob of digest %.80q and size %d", d.Digest, d.Size)
	}
	if st, err := os.Stat(s.blobPath(d.Digest)); err == nil && st.Mode().IsRegular() && st.Size() == d.Size {
		touch(s.blobPath(d.Digest))
		_, err := io.Copy(io.Discard, r)
		return err
	}
	return s.save(r, d)
}
