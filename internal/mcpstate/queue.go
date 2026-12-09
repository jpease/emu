package mcpstate

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/jpease/emu/internal/mcpauth"
	"github.com/jpease/emu/internal/mcpgw"
	"github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/sys"
)

// Statuses of a queued call (design 8.3): what the owner has said about it. Whether a request for it has gone out is
// QueuedCall.Sent, not a status.
const (
	StatusQueued   = "queued"
	StatusDeclined = "declined"
)

// QueuedCall is one write call a session queued, as emu run recorded it: the arguments are the gateway's re-encoding,
// kept byte for byte, so the display, the confirmation and the filing all use what the gateway classified.
type QueuedCall struct {
	ID      string    `json:"id"`
	Server  string    `json:"server"`
	Tool    string    `json:"tool"`
	Args    string    `json:"args"` // the JSON text, as a string so no re-encoding touches it
	DefHash string    `json:"def_hash"`
	Session string    `json:"session"`
	Time    time.Time `json:"time"`
	Status  string    `json:"status"`
	Sent    time.Time `json:"sent,omitzero"`   // a request for the call went out at this time and no outcome came back: it may have run
	Error   string    `json:"error,omitempty"` // why the last attempt failed, sanitized and cut; the call stays queued
}

// FiledLock names the lock (config.Config.LockFile) that serializes changes to slug's filed record: emu mcp file
// appending a call, and emu run marking calls staged.
func FiledLock(slug repo.Slug) string { return "mcp-filed-" + slug.String() }

// RunLock names the lock one emu mcp file holds while it runs a call of slug's queue. The operating system drops it
// with the process, so a held lock is a run in progress, and a Sent call whose lock is free was cut off.
func RunLock(slug repo.Slug) string { return "mcp-run-" + slug.String() }

// QueueDir holds slug's queued calls, one ID.json file each.
func QueueDir(stateDir string, slug repo.Slug) string {
	return filepath.Join(Dir(stateDir), "queue", slug.String())
}

// FiledPath is the record of slug's filed calls.
func FiledPath(stateDir string, slug repo.Slug) string {
	return filepath.Join(Dir(stateDir), "filed", slug.String()+".json")
}

var (
	queueID = regexp.MustCompile(`^mcp-[0-9a-f]{8}$`)
	sha256H = regexp.MustCompile(`^[0-9a-f]{64}$`)
)

// CheckID refuses anything but a queue ID (mcp- and 8 hex digits): it names a file.
func CheckID(id string) error {
	if !queueID.MatchString(id) {
		return fmt.Errorf("%q is not a queued call ID (mcp- and 8 hex digits)", id)
	}
	return nil
}

// ArgsChecksum is the SHA-256 of the arguments serialized with sorted keys, the checksum the audit log names.
func ArgsChecksum(args string) (string, error) {
	v, err := mcpgw.Decode([]byte(args))
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(mcpgw.Canonical(v))
	return hex.EncodeToString(sum[:]), nil
}

// FromEvent checks a queue event from the gateway and turns it into a queued call. The gateway is not trusted with
// the host's files: the server must be one the session was configured with, the arguments must decode strictly to an
// object within the size limit, and the ID must be the one they hash to.
func FromEvent(q *mcpgw.Queued, servers map[string]bool, session string, now time.Time) (QueuedCall, error) {
	if q == nil {
		return QueuedCall{}, errors.New("a queue event without a call")
	}
	if !servers[q.Server] {
		return QueuedCall{}, fmt.Errorf("a queued call for %q, which the session does not have", sys.SanitizeLine(q.Server))
	}
	if q.Tool == "" || len(q.Tool) > 128 || sys.SanitizeLine(q.Tool) != q.Tool {
		return QueuedCall{}, errors.New("a queued call with an invalid tool name")
	}
	if len(q.Args) > mcpgw.MaxQueueArgs {
		return QueuedCall{}, errors.New("a queued call over the argument size limit")
	}
	v, err := mcpgw.Decode(q.Args)
	if err != nil {
		return QueuedCall{}, fmt.Errorf("a queued call whose arguments do not decode: %v", err)
	}
	args, ok := v.(*mcpgw.Object)
	if !ok {
		return QueuedCall{}, errors.New("a queued call whose arguments are not an object")
	}
	if id := mcpgw.QueueID(q.Server, q.Tool, args); q.ID != id {
		return QueuedCall{}, errors.New("a queued call whose ID does not match its arguments")
	}
	if q.DefHash != "" && !sha256H.MatchString(q.DefHash) {
		return QueuedCall{}, errors.New("a queued call with an invalid definition hash")
	}
	return QueuedCall{ID: q.ID, Server: q.Server, Tool: q.Tool, Args: string(q.Args),
		DefHash: q.DefHash, Session: session, Time: now.UTC(), Status: StatusQueued}, nil
}

// SaveQueued writes c into dir unless a call with its ID is already there: an identical call adds nothing, and a
// declined one stays declined.
func SaveQueued(dir string, c QueuedCall) (bool, error) {
	if err := CheckID(c.ID); err != nil {
		return false, err
	}
	p := filepath.Join(dir, c.ID+".json")
	if _, err := os.Lstat(p); err == nil {
		return false, nil
	}
	return true, writeCall(dir, c)
}

func writeCall(dir string, c QueuedCall) error {
	if err := mcpauth.PrivateDir(dir); err != nil {
		return err
	}
	b, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	return mcpauth.WriteFileAtomic(filepath.Join(dir, c.ID+".json"), append(b, '\n'), 0o600)
}

// ListQueued returns dir's queued calls, oldest first.
func ListQueued(dir string) ([]QueuedCall, error) {
	ents, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []QueuedCall
	for _, e := range ents {
		id, ok := strings.CutSuffix(e.Name(), ".json")
		if !ok || CheckID(id) != nil || !e.Type().IsRegular() {
			continue
		}
		c, err := LoadQueued(dir, id)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	slices.SortStableFunc(out, func(a, b QueuedCall) int { return a.Time.Compare(b.Time) })
	return out, nil
}

// LoadQueued reads the call id of dir.
func LoadQueued(dir, id string) (QueuedCall, error) {
	if err := CheckID(id); err != nil {
		return QueuedCall{}, err
	}
	p := filepath.Join(dir, id+".json")
	b, err := os.ReadFile(p)
	if err != nil {
		return QueuedCall{}, err
	}
	var c QueuedCall
	if err := json.Unmarshal(b, &c); err != nil {
		return QueuedCall{}, fmt.Errorf("%s: %w", p, err)
	}
	if c.ID != id {
		return QueuedCall{}, fmt.Errorf("%s: holds call %q", p, sys.SanitizeLine(c.ID))
	}
	return c, nil
}

// Decline records the owner's no: the call stays listed as declined, and only naming its ID at a terminal files it.
func Decline(dir, id string) error {
	c, err := LoadQueued(dir, id)
	if err != nil {
		return err
	}
	c.Status = StatusDeclined
	return writeCall(dir, c)
}

// MarkSent records, before a request for call id leaves the host, that the call may run from now on. Only an
// outcome (the filed record) or RecordFailure with a request that never went out clears the mark, so a process
// killed after the request and before its record leaves the call marked. The caller holds the run lock.
func MarkSent(dir, id string, now time.Time) error {
	c, err := LoadQueued(dir, id)
	if err != nil {
		return err
	}
	c.Sent = now.UTC()
	return writeCall(dir, c)
}

// RecordFailure keeps call id queued after an attempt that failed, and records msg as why. sent is the call's Sent
// mark afterwards: the time its request went out, or the mark it had before the attempt when the request never did.
// The caller holds the run lock.
func RecordFailure(dir, id, msg string, sent time.Time) error {
	c, err := LoadQueued(dir, id)
	if err != nil {
		return err
	}
	c.Error, c.Sent = msg, sent.UTC()
	return writeCall(dir, c)
}

// DropQueued deletes the call id of dir.
func DropQueued(dir, id string) error {
	if err := CheckID(id); err != nil {
		return err
	}
	return os.Remove(filepath.Join(dir, id+".json"))
}

// FiledCall is the record a filed call leaves: no arguments, only their checksum.
type FiledCall struct {
	ID      string    `json:"id"`
	ArgsSHA string    `json:"args_sha256"`
	Server  string    `json:"server"`
	Tool    string    `json:"tool"`
	Time    time.Time `json:"time"`
	OK      bool      `json:"ok"`
	Result  string    `json:"result"` // the sanitized result or error, cut at 8 KiB
	Staged  bool      `json:"staged,omitempty"`
}

// LoadFiled reads the filed record at path; a missing file is an empty record.
func LoadFiled(path string) ([]FiledCall, error) {
	b, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []FiledCall
	if err := json.Unmarshal(b, &out); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return out, nil
}

// SaveFiled replaces the filed record at path.
func SaveFiled(path string, calls []FiledCall) error {
	if err := mcpauth.PrivateDir(filepath.Dir(path)); err != nil {
		return err
	}
	b, err := json.MarshalIndent(calls, "", "  ")
	if err != nil {
		return err
	}
	return mcpauth.WriteFileAtomic(path, append(b, '\n'), 0o600)
}

// AppendFiled adds c to the filed record at path, reading the record afresh, so a call or a Staged mark another
// process wrote since the caller last looked is kept. The caller holds the FiledLock.
func AppendFiled(path string, c FiledCall) error {
	filed, err := LoadFiled(path)
	if err != nil {
		return err
	}
	return SaveFiled(path, append(filed, c))
}

// RemoveRepo deletes slug's queue and filed record, as emu rm and emu gc --delete of its last workspace do for the
// outbox's drafts. The audit log stays for its retention.
func RemoveRepo(stateDir string, slug repo.Slug) error {
	if slug.String() == "" {
		return errors.New("no repo")
	}
	if err := os.RemoveAll(QueueDir(stateDir, slug)); err != nil {
		return err
	}
	if err := os.Remove(FiledPath(stateDir, slug)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}
