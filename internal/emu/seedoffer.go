package emu

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/driver"
	"github.com/jpease/emu/internal/homeseed"
	"github.com/jpease/emu/internal/importer"
	"github.com/jpease/emu/internal/policy"
	"github.com/jpease/emu/internal/sys"
	"github.com/jpease/emu/internal/tool"
)

// seedPlace is where a tool keeps the owner's instructions below a home.
type seedPlace struct {
	env  string   // the variable that moves dir on the host; "" for none
	dir  string   // relative to HOME
	take []string // the instruction files and directories offered whole
	each []string // directories offered child by child (homeseed.Candidate.Each)
}

// seedPlaces are the paths an attended run may offer for home_seed (D-661): instruction files, skills, commands and
// agent definitions. Settings files, logins and session stores are never listed here (D-527).
var seedPlaces = map[tool.Tool][]seedPlace{
	tool.ToolClaude: {{env: "CLAUDE_CONFIG_DIR", dir: ".claude", take: []string{"CLAUDE.md", "skills", "commands", "agents"}}},
	// codex unpacks its own skills into skills/.system, and calls its commands prompts.
	tool.ToolCodex: {{env: "CODEX_HOME", dir: ".codex", take: []string{"AGENTS.md", "AGENTS.override.md", "prompts", "agents"}, each: []string{"skills"}},
		{dir: ".agents", take: []string{"skills"}}},
	tool.ToolGemini: {{dir: ".gemini", take: []string{"GEMINI.md", "skills", "commands", "agents"}}},
	tool.ToolOmp:    {{env: "PI_CODING_AGENT_DIR", dir: ".omp/agent", take: []string{"AGENTS.md", "skills", "commands", "agents"}}},
}

// seedCandidates are the host paths of t's seedPlaces for the owner's home, with env the host's environment.
func seedCandidates(t tool.Tool, home string, env func(string) string) []homeseed.Candidate {
	var cs []homeseed.Candidate
	for _, p := range seedPlaces[t] {
		dir := filepath.Join(home, filepath.FromSlash(p.dir))
		if p.env != "" && filepath.IsAbs(env(p.env)) {
			dir = filepath.Clean(env(p.env))
		}
		add := func(names []string, each bool) {
			for _, n := range names {
				cs = append(cs, homeseed.Candidate{Src: filepath.Join(dir, n), Dest: path.Join(p.dir, n), Each: each})
			}
		}
		add(p.take, false)
		add(p.each, true)
	}
	return cs
}

// seedOffer asks once whether sessions get the owner's instructions through home_seed.
type seedOffer struct {
	con        sys.Console
	home       string
	extra      []string // emu's own directories, never seeded
	env        func(string) string
	declined   string // the file whose presence says the owner declined
	policyFile string // for messages
	set        func([]homeseed.Entry) error
	scan       func([]homeseed.Source) importer.FileScan
}

// run lists what the host has for t and asks. It returns the entries it added to the policy, none when there is
// nothing to offer, when the owner declines, which it remembers, or when the policy file cannot be edited.
func (s seedOffer) run(t tool.Tool) ([]homeseed.Entry, error) {
	if !s.con.CanAsk() {
		return nil, nil
	}
	if _, err := os.Stat(s.declined); !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	found, left, err := homeseed.Offer(s.home, s.extra, seedCandidates(t, s.home, s.env))
	if err != nil || len(found) == 0 {
		return nil, err
	}
	if found, left, err = s.withoutSecrets(found, left); err != nil || len(found) == 0 {
		return nil, err
	}
	s.say("Sessions start without your own %s instructions. This host has:\n\n", t)
	for _, e := range found {
		s.say("  %s\n", e)
	}
	for _, l := range left {
		s.say("  left out: %s\n    %s\n", l.Path, l.Why)
	}
	s.say("\n  Skills, commands and agents are instructions an agent executes. Each session\n" +
		"  gets a fresh copy, and its agent can edit that copy until the session ends.\n\n")
	con := s.con
	con.In = byteReader{s.con.In}
	yes, err := con.Ask(fmt.Sprintf("Copy these into every repo's sessions (home_seed in %s)?", s.policyFile))
	if err != nil {
		return nil, err
	}
	if !yes {
		if err := s.decline(); err != nil {
			return nil, err
		}
		sys.Say(s.con.Out, sys.NoteLine, "emu will not ask again; home_seed in %s adds them later", s.policyFile)
		return nil, nil
	}
	if err := s.set(found); err != nil {
		sys.Say(s.con.Out, sys.WarnLine, "home_seed is not set: %v; this session starts without them\n  fix: add at the top of %s:\n%s",
			err, s.policyFile, policy.HomeSeedLines(found))
		return nil, nil
	}
	return found, nil
}

// withoutSecrets moves the entries gitleaks finds a secret in from found to left: a start would refuse them. Files it
// cannot scan are not offered at all, for the same reason.
func (s seedOffer) withoutSecrets(found []homeseed.Entry, left []homeseed.LeftOut) ([]homeseed.Entry, []homeseed.LeftOut, error) {
	var files []homeseed.Source
	var of []int // the entry each file belongs to
	for i, e := range found {
		seed, err := homeseed.Check(s.home, s.extra, []homeseed.Entry{e})
		if err != nil {
			return nil, nil, err
		}
		for _, f := range seed.Sources() {
			files, of = append(files, f), append(of, i)
		}
	}
	res := s.scan(files)
	if res.Failure != "" {
		sys.Say(s.con.Out, sys.NoteLine, "your own instructions are not offered: cannot scan them for secrets: %s", sys.SanitizeLine(res.Failure))
		return nil, nil, nil
	}
	secret := map[int]bool{}
	for _, f := range res.Findings {
		i := of[f.File]
		if !secret[i] {
			left = append(left, homeseed.LeftOut{Path: found[i].From,
				Why: fmt.Sprintf("gitleaks found a secret: %s:%d  %s", files[f.File].Path, f.Line, sys.SanitizeLine(f.Rule))})
		}
		secret[i] = true
	}
	var clean []homeseed.Entry
	for i, e := range found {
		if !secret[i] {
			clean = append(clean, e)
		}
	}
	return clean, left, nil
}

func (s seedOffer) say(format string, a ...any) { _, _ = fmt.Fprintf(s.con.Out, format, a...) }

// decline records that the owner said no.
func (s seedOffer) decline() error {
	if err := os.MkdirAll(filepath.Dir(s.declined), 0o700); err != nil {
		return err
	}
	return config.WriteAtomic(s.declined, nil, 0o600)
}

// seedDeclinedFile is the record of a declined offer in the state every emu instance of the host shares.
const seedDeclinedFile = "home-seed-declined"

// offerHomeSeed makes the offer for an attended run whose policy does not set home_seed, and gives this session what
// the owner accepts.
func offerHomeSeed(c *config.Config, o *driver.RunOptions, r *resolvedRun) error {
	con := console()
	if !con.CanAsk() {
		return nil
	}
	p, err := policy.Load(c)
	if err != nil || p.HomeSeedSet {
		return err
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	entries, err := seedOffer{con: con, home: home, extra: []string{c.ConfigDir, c.StateDir, c.TmpDir}, env: os.Getenv,
		declined: filepath.Join(c.HostStateDir, seedDeclinedFile), policyFile: filepath.Join(c.ConfigDir, policy.PolicyFile),
		set:  func(es []homeseed.Entry) error { return policy.SetHomeSeed(c, es) },
		scan: func(files []homeseed.Source) importer.FileScan { return scanSources(c, files) }}.run(o.Tool)
	if err != nil || len(entries) == 0 {
		return err
	}
	o.HomeSeed = entries
	if r.homeSeed, err = checkHomeSeed(c, entries); err != nil {
		return err
	}
	skipped, err := refuseSecrets(c, r.homeSeed.Sources())
	if skipped {
		noteUnscanned()
	}
	return err
}
