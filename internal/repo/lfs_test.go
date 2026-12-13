package repo

import (
	"archive/tar"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// lfsObject is content's pointer and the pointer file's text.
func lfsObject(content string) (LFSPointer, string) {
	sum := sha256.Sum256([]byte(content))
	p := LFSPointer{OID: hex.EncodeToString(sum[:]), Size: int64(len(content))}
	return p, fmt.Sprintf("%s\noid sha256:%s\nsize %d\n", lfsVersion, p.OID, p.Size)
}

func TestParseLFSPointer(t *testing.T) {
	p, text := lfsObject("fixture bytes")
	oid := "oid sha256:" + p.OID + "\n"
	for _, tc := range []struct {
		name string
		in   string
		ok   bool
	}{
		{"valid", text, true},
		{"extension key before oid", lfsVersion + "\next-0-foo sha256:" + strings.Repeat("b", 64) + "\n" + oid + "size 13\n", true},
		{"oversize", text + "x-pad " + strings.Repeat("z", LFSPointerMax) + "\n", false},
		{"no final newline", strings.TrimSuffix(text, "\n"), false},
		{"other version", "version https://hawser.github.com/spec/v1\n" + oid + "size 13\n", false},
		{"version not first", oid + lfsVersion + "\nsize 13\n", false},
		{"keys out of order", lfsVersion + "\nsize 13\n" + oid, false},
		{"repeated key", lfsVersion + "\n" + oid + oid + "size 13\n", false},
		{"no size", lfsVersion + "\n" + oid, false},
		{"no oid", lfsVersion + "\nsize 13\n", false},
		{"size not decimal", lfsVersion + "\n" + oid + "size 0x0d\n", false},
		{"size with leading zero", lfsVersion + "\n" + oid + "size 013\n", false},
		{"negative size", lfsVersion + "\n" + oid + "size -1\n", false},
		{"sha512 oid", lfsVersion + "\noid sha512:" + strings.Repeat("a", 128) + "\nsize 13\n", false},
		{"short oid", lfsVersion + "\noid sha256:" + p.OID[:63] + "\nsize 13\n", false},
		{"uppercase oid", lfsVersion + "\noid sha256:" + strings.ToUpper(p.OID) + "\nsize 13\n", false},
		{"line without value", lfsVersion + "\n" + oid + "size\n", false},
		{"empty", "", false},
	} {
		got, ok := ParseLFSPointer([]byte(tc.in))
		if ok != tc.ok || (ok && got != p) {
			t.Errorf("%s: ParseLFSPointer = %+v, %v; want ok=%v", tc.name, got, ok, tc.ok)
		}
	}
}

// An object's place in the store is the one git-lfs uses, so git lfs reads what emu writes.
func TestLFSObjectPath(t *testing.T) {
	oid := "4d7a214614ab2935c943f9e0ff69d22eadbb8f32b1258daaa5e2ca24d17e2393"
	if got, want := LFSObjectRel(oid), "4d/7a/"+oid; got != want {
		t.Errorf("LFSObjectRel = %q, want %q", got, want)
	}
	repo := limitsRepo(t)
	dir, err := LFSObjectsDir(context.Background(), repo)
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(repo, ".git", "lfs", "objects"); dir != want {
		t.Errorf("LFSObjectsDir = %q, want %q", dir, want)
	}
}

// putObject writes content as an object of the store dir and returns its pointer.
func putObject(t *testing.T, dir, content string) LFSPointer {
	t.Helper()
	p, _ := lfsObject(content)
	if err := WriteLFSObject(dir, p, strings.NewReader(content)); err != nil {
		t.Fatal(err)
	}
	return p
}

// A write keeps nothing, not even its temporary file, unless the content is exactly the pointer's object.
func TestWriteLFSObjectRefusesMismatch(t *testing.T) {
	p, _ := lfsObject("the real content")
	for name, content := range map[string]string{
		"other content, same size": "the fake content",
		"longer":                   "the real content, and more",
		"shorter":                  "the real",
	} {
		dir := t.TempDir()
		if err := WriteLFSObject(dir, p, strings.NewReader(content)); !errors.Is(err, ErrLFSMismatch) {
			t.Errorf("%s: err = %v, want ErrLFSMismatch", name, err)
		}
		left, _ := filepath.Glob(filepath.Join(dir, "*", "*", "*"))
		if len(left) != 0 {
			t.Errorf("%s: left %q in the store", name, left)
		}
	}
	dir := t.TempDir()
	if err := WriteLFSObject(dir, p, strings.NewReader("the real content")); err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(LFSObjectRel(p.OID)))); err != nil || string(b) != "the real content" {
		t.Errorf("stored %q, %v", b, err)
	}
}

// tarNames lists the entries of a tar.
func tarNames(t *testing.T, b []byte) []string {
	t.Helper()
	var names []string
	tr := tar.NewReader(bytes.NewReader(b))
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return names
		}
		if err != nil {
			t.Fatal(err)
		}
		names = append(names, h.Name)
	}
}

// Staging from the host's store copies an object only when it is its pointer's; one the store lacks or holds damaged
// is counted and left out.
func TestWriteLFSTarLeavesOutMissingAndDamaged(t *testing.T) {
	store := t.TempDir()
	good := putObject(t, store, "good object")
	damaged := putObject(t, store, "damaged object")
	if err := os.WriteFile(filepath.Join(store, filepath.FromSlash(LFSObjectRel(damaged.OID))), []byte("damaged OBJECT"), 0o644); err != nil {
		t.Fatal(err)
	}
	missing, _ := lfsObject("never fetched")
	var b bytes.Buffer
	s, err := WriteLFSTar(&b, store, []LFSPointer{good, damaged, missing})
	if err != nil {
		t.Fatal(err)
	}
	if s != (LFSStaged{Copied: 1, Bytes: good.Size, Missing: 1, Damaged: 1}) {
		t.Errorf("staged %+v", s)
	}
	if got := tarNames(t, b.Bytes()); !slices.Equal(got, []string{LFSObjectRel(good.OID)}) {
		t.Errorf("tar holds %q, want only the good object", got)
	}
}

type tarEntry struct {
	name, body string
	typ        byte
}

func makeTar(t *testing.T, entries []tarEntry) []byte {
	t.Helper()
	var b bytes.Buffer
	tw := tar.NewWriter(&b)
	for _, e := range entries {
		h := &tar.Header{Name: e.name, Mode: 0o644, Size: int64(len(e.body)), Typeflag: e.typ}
		if e.typ == tar.TypeSymlink {
			h.Size, h.Linkname = 0, e.body
		}
		if err := tw.WriteHeader(h); err != nil {
			t.Fatal(err)
		}
		if e.typ == tar.TypeReg {
			if _, err := tw.Write([]byte(e.body)); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// What the workspace sends is untrusted: only an object asked for, under its own name, of its pointer's size and
// sha256, is written. Anything else is refused and leaves nothing in the store.
func TestReceiveLFSTarKeepsOnlyWantedObjects(t *testing.T) {
	wanted, _ := lfsObject("wanted object")
	forged, _ := lfsObject("forged object")
	unasked, _ := lfsObject("unasked object")
	wrongSize, _ := lfsObject("wrong size")
	want := map[string]LFSPointer{wanted.OID: wanted, forged.OID: forged, wrongSize.OID: wrongSize}
	in := makeTar(t, []tarEntry{
		{LFSObjectRel(wanted.OID), "wanted object", tar.TypeReg},
		{LFSObjectRel(wanted.OID), "wanted object", tar.TypeReg},           // sent twice
		{LFSObjectRel(forged.OID), "FORGED object", tar.TypeReg},           // same size, other content
		{LFSObjectRel(unasked.OID), "unasked object", tar.TypeReg},         // a valid object nobody asked for
		{LFSObjectRel(wrongSize.OID), "wrong size!!", tar.TypeReg},         // header size is not the pointer's
		{"x/../" + LFSObjectRel(forged.OID), "forged object", tar.TypeReg}, // not its own name
		{LFSObjectRel(forged.OID), "/etc/passwd", tar.TypeSymlink},
	})
	dir := t.TempDir()
	got, err := ReceiveLFSTar(bytes.NewReader(in), dir, want)
	if err != nil {
		t.Fatal(err)
	}
	if got != (LFSReceived{Copied: 1, Bytes: wanted.Size, Refused: 6}) {
		t.Errorf("received %+v, want the wanted object copied and six entries refused", got)
	}
	var stored []string
	_ = filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			rel, _ := filepath.Rel(dir, p)
			stored = append(stored, filepath.ToSlash(rel))
		}
		return err
	})
	if !slices.Equal(stored, []string{LFSObjectRel(wanted.OID)}) {
		t.Errorf("store holds %q, want only the wanted object", stored)
	}
}

// commitPath commits content at path without running any filter (testgit cuts the user's git-lfs config off).
func commitPath(t *testing.T, dir, path, content string) {
	t.Helper()
	full := filepath.Join(dir, path)
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	commitAll(t, dir)
}

// The pointers a seed copies objects for are those at paths .gitattributes gives filter=lfs, in any directory; pointer
// text at another path, and a pointer of a branch not seeded, are not followed.
func TestLFSTreePointersFollowsAttributes(t *testing.T) {
	dir := limitsRepo(t)
	tracked, trackedText := lfsObject("tracked content")
	untracked, untrackedText := lfsObject("untracked content")
	commitPath(t, dir, "assets/.gitattributes", "*.bin filter=lfs diff=lfs merge=lfs -text\n")
	commitPath(t, dir, "assets/model.bin", trackedText)
	commitPath(t, dir, "assets/copy.bin", trackedText)
	commitPath(t, dir, "notes/pointer.txt", untrackedText)
	commitPath(t, dir, "assets/big.bin", strings.Repeat("x", LFSPointerMax+1))
	gitT(t, dir, "checkout", "-q", "-b", "other")
	other, otherText := lfsObject("other branch content")
	commitPath(t, dir, "assets/other.bin", otherText)
	gitT(t, dir, "checkout", "-q", "main")

	got, err := LFSTreePointers(context.Background(), dir, "refs/heads/main")
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(got, []LFSPointer{tracked}) {
		t.Errorf("LFSTreePointers = %+v, want only %+v (not %+v or %+v)", got, tracked, untracked, other)
	}
	if left, _ := filepath.Glob(filepath.Join(dir, ".git", "emu-lfs-index-*")); len(left) > 0 {
		t.Errorf("temporary index left behind: %q", left)
	}
	if plain, err := LFSTreePointers(context.Background(), limitsRepo(t), "HEAD"); err != nil || len(plain) != 0 {
		t.Errorf("repo without LFS: %+v, %v", plain, err)
	}
}

// Import's pointers are the new blobs that read as pointers, wherever they sit.
func TestLFSPointersInListsNewPointersOnly(t *testing.T) {
	dir := limitsRepo(t)
	old, oldText := lfsObject("already on the host")
	commitPath(t, dir, "old.bin", oldText)
	base := gitT(t, dir, "rev-parse", "HEAD")
	fresh, freshText := lfsObject("added by the session")
	commitPath(t, dir, "new.bin", freshText)
	commitPath(t, dir, "plain.txt", "not a pointer\n")
	got, err := LFSPointersIn(context.Background(), dir, "HEAD", "--not", base)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(got, []LFSPointer{fresh}) {
		t.Errorf("LFSPointersIn = %+v, want only %+v (not %+v)", got, fresh, old)
	}
}
