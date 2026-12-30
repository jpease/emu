package cli

import (
	"cmp"
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/jpease/emu/internal/config"
	"github.com/jpease/emu/internal/policy"
	"github.com/jpease/emu/internal/proxy"
	"github.com/jpease/emu/internal/repo"
	"github.com/jpease/emu/internal/sys"
	"github.com/jpease/emu/internal/tool"
)

const (
	policyCheckUsage = `usage: emu policy check [--json] HOST [--net llm|dev] [--tool TOOL] [--repo PATH]

Report, per egress profile and tool, whether the proxy would allow HOST to that tool's sessions, and the allowlist or
policy.toml entry that decides it. Runs no session; exits 0 for a denied host too.

  HOST         an exact hostname, as the allowlists list them
  --net NET    check only this profile (default: both)
  --tool TOOL  check only this tool's sessions: claude, codex, gemini, omp or shell (default: every tool)
  --repo PATH  check the sessions of the repo at PATH: its [repo] table's allow_llm, allow_dev and
               allow_presets count too
  --json       print one JSON object instead of the lines

Docs: {docs}/reference/allowlist.md#checking-a-host
`
	deniedAllowText = `usage: emu denied [--json] [--session NAME] [--repo PATH] [--all] [N]
       emu denied --allow HOST [--net llm|dev] [--repo PATH] [--yes]

Show the last N (default 40) denied proxy requests and the session that made each. With --allow, add HOST to the
allowlist in policy.toml after asking; 'emu reload' then serves a global host.

  --session NAME  only the requests of session NAME (the id in the session column and in emu log --json)
  --repo PATH     only the requests of the sessions of the repo at PATH
  --all           include the macOS VM's background traffic (vm-background)
  --json          print a JSON array, one object per request; not with --allow
  --allow HOST    add HOST to allow_dev (or allow_llm with --net llm) in policy.toml, for every session of that profile
  --net NET       with --allow: the profile whose list gets HOST (default dev)
  --repo PATH     with --allow: add HOST to the [repo] table of the repo at PATH instead, for its sessions only
                  a package or image registry's host is refused there, and warned about without --repo
  --yes           with --allow: add without asking; a security override that still needs a terminal

Docs: {docs}/reference/allowlist.md#reading-the-proxy-log
`
)

// netFlag reads the value of --net at args[i], returning it with the index consumed.
func netFlag(args []string, i int) (proxy.NetProfile, int, error) {
	if i+1 >= len(args) {
		return "", i, sys.UsageError{Msg: "--net needs a value"}
	}
	n, err := proxy.ParseNetProfile(args[i+1])
	if err != nil {
		return "", i, sys.UsageError{Msg: err.Error()}
	}
	return n, i + 1, nil
}

func parseHostOperand(s string) (proxy.Host, error) {
	h, err := proxy.ParseHost(s)
	if err != nil {
		return "", sys.UsageError{Msg: fmt.Sprintf("bad host %q: %v", s, err)}
	}
	return h, nil
}

type policyCheckCommand struct {
	json bool             // --json: print a policyCheckDoc
	host string           // validated when the command runs
	net  proxy.NetProfile // "" is both
	tool tool.Tool        // "" is every tool
	repo string           // --repo as given; "" is none
	root string           // the repo's resolved root, which Exec sets from repo
}

func parsePolicyCheck(args []string) (Command, error) {
	var o policyCheckCommand
	var pos []string
	args, o.json = sys.TakeFlag(args, "--json")
	for i := 0; i < len(args); i++ {
		switch a := args[i]; {
		case a == "--net":
			n, j, err := netFlag(args, i)
			if err != nil {
				return nil, err
			}
			o.net, i = n, j
		case a == "--tool":
			if i+1 >= len(args) {
				return nil, sys.UsageError{Msg: "--tool needs a value"}
			}
			t, err := tool.ParseTool(args[i+1])
			if err != nil {
				return nil, err
			}
			o.tool, i = t, i+1
		case a == "--repo":
			if i+1 >= len(args) {
				return nil, sys.UsageError{Msg: "--repo needs a value"}
			}
			o.repo, i = args[i+1], i+1
		case sys.IsHelp(a):
			return nil, sys.UsageError{Help: true}
		case strings.HasPrefix(a, "-"):
			return nil, sys.UsageError{Msg: "unknown option: " + a}
		default:
			pos = append(pos, a)
		}
	}
	switch {
	case len(pos) == 0:
		return nil, sys.UsageError{Msg: "need a HOST"}
	case len(pos) > 1:
		return nil, sys.UsageError{Msg: "unexpected argument: " + pos[1]}
	}
	o.host = pos[0]
	return o, nil
}

func (o policyCheckCommand) Exec(c *config.Config) error {
	p, err := policy.Load(c)
	if err != nil {
		return err
	}
	if o.root, err = resolveRepoFlag(o.repo); err != nil {
		return err
	}
	report := o.report
	if o.json {
		report = o.reportJSON
	}
	if err := report(os.Stdout, c, p); err != nil {
		return err
	}
	warnStaleProxy(os.Stderr, c, func() (string, bool) { return runningProxyDigest(context.Background(), c) })
	return nil
}

// resolveRepoFlag is the resolved root of the repo a --repo value names, or "" for none.
func resolveRepoFlag(arg string) (string, error) {
	if arg == "" {
		return "", nil
	}
	root, err := repo.ResolveRepo(context.Background(), arg)
	if err != nil {
		return "", err
	}
	return root.String(), nil
}

// repoSource is the source a policyCheckRow or a refusal names for a match: the policy file and key for the policy's
// lists (the repo's table for its own, the table path as the policy resolves it), else the list file as given.
func repoSource(c *config.Config, p *policy.Policy, root, source string) string {
	file := filepath.Join(c.ConfigDir, policy.PolicyFile)
	if key, ok := strings.CutPrefix(source, proxy.SourceRepo); ok {
		table, _ := p.RepoTable(root)
		return fmt.Sprintf("%s [repo.%q] %s", file, table, key)
	}
	if strings.HasPrefix(source, "allow_") {
		return file + " " + source
	}
	return source
}

// extrasFor are the policy's extra hosts for the container sessions of the repo at root ("" for none: the global
// lists alone).
func extrasFor(p *policy.Policy, root string) proxy.Extras {
	x := proxy.Extras{LLM: p.AllowLLM, Dev: p.AllowDev}
	if root != "" {
		x.RepoLLM, x.RepoDev = p.RepoAllow(root)
		x.RepoPresets = p.RepoPresets(root)
	}
	return x
}

// warnStaleProxy tells on w when the running proxy serves an older allowlist than the current policy renders. It is a
// warning, on stderr so that --json output stays whole: a failure to compare only says so.
func warnStaleProxy(w io.Writer, c *config.Config, running func() (string, bool)) {
	msg, err := policy.StaleProxyWarning(c, running)
	if err != nil {
		msg = fmt.Sprintf("cannot compare the running proxy with the current policy: %v", err)
	}
	if msg != "" {
		sys.Say(w, sys.WarnLine, "%s", msg)
	}
}

// policyCheckDoc is `emu policy check --json`: Host and one result per egress profile and tool (llm and dev for each
// tool, then, without --net and --tool, the mcp listener), in the order the text report prints them. A denied host is
// an answer, not a failure: the command still exits 0, and Allowed says what the proxy would do.
type policyCheckDoc struct {
	Host    string           `json:"host"`
	Results []policyCheckRow `json:"results"`
}

// policyCheckRow is one line of the report. Profile is llm, dev or mcp; Tool is the tool whose sessions it is about, ""
// for mcp. Source is the allowlist file or the policy.toml key that decides it, and Entry the entry that matches, both
// "" when none does. ForwarderOnly says the host is the provider API host of a tool whose key the key forwarder holds:
// a held-key session reaches it only through the forwarder (Allowed is then true); HeldKeyForwarderOnly says the same
// for a session that holds a key while the entry allows the host to every other session, and HeldKeyDenied that such a
// session does not reach it at all. Detail is the line's text.
type policyCheckRow struct {
	Profile              string `json:"profile"`
	Tool                 string `json:"tool"`
	Allowed              bool   `json:"allowed"`
	Source               string `json:"source"`
	Entry                string `json:"entry"`
	ForwarderOnly        bool   `json:"forwarder_only"`
	HeldKeyForwarderOnly bool   `json:"held_key_forwarder_only"`
	HeldKeyDenied        bool   `json:"held_key_denied"`
	Detail               string `json:"detail"`
}

// rows is the report as data: one row per profile and tool, and the mcp listener's.
func (o policyCheckCommand) rows(c *config.Config, p *policy.Policy) (proxy.Host, []policyCheckRow, error) {
	host, err := parseHostOperand(o.host)
	if err != nil {
		return "", nil, err
	}
	profiles := []proxy.NetProfile{proxy.NetLLM, proxy.NetDev}
	if o.net != "" {
		profiles = []proxy.NetProfile{o.net}
	}
	tools := []tool.Tool{o.tool}
	if o.tool == "" {
		tools = nil
		for _, s := range tool.ToolTable() {
			tools = append(tools, s.Tool)
		}
	}
	rows := []policyCheckRow{}
	for _, n := range profiles {
		for _, t := range tools {
			row, err := toolRow(c, p, o.root, n, t, host)
			if err != nil {
				return "", nil, err
			}
			rows = append(rows, row)
		}
	}
	if o.net == "" && o.tool == "" {
		rows = append(rows, mcpRow(c, p, host))
	}
	return host, rows, nil
}

// report prints one line per profile and tool: whether that tool's sessions reach the host, which entry decides it,
// and, for a tool the key forwarder holds a key for, whether a held-key session is denied the host or reaches it only
// through its forwarder.
func (o policyCheckCommand) report(w io.Writer, c *config.Config, p *policy.Policy) error {
	_, rows, err := o.rows(c, p)
	if err != nil {
		return err
	}
	for _, r := range rows {
		verdict, kind, tool := "denied", sys.WarnLine, r.Tool
		if r.Allowed {
			verdict, kind = "allowed", sys.StepLine
		}
		if tool == "" {
			tool = "-"
		}
		_, _ = fmt.Fprintf(w, "%-4s %-6s %s %s\n", r.Profile, tool, sys.Mark(w, kind, fmt.Sprintf("%-8s", verdict)), r.Detail)
	}
	return nil
}

// reportJSON writes the report as a policyCheckDoc.
func (o policyCheckCommand) reportJSON(w io.Writer, c *config.Config, p *policy.Policy) error {
	host, rows, err := o.rows(c, p)
	if err != nil {
		return err
	}
	return sys.WriteJSON(w, policyCheckDoc{Host: string(host), Results: rows})
}

// toolRow is the row of tool t's sessions on profile n; root is the repo whose table's hosts count too, "" for none.
func toolRow(c *config.Config, p *policy.Policy, root string, n proxy.NetProfile, t tool.Tool, host proxy.Host) (policyCheckRow, error) {
	classes := proxy.ToolClasses(t)
	x := extrasFor(p, root)
	m, err := proxy.MatchHost(c.Root, n, classes[0], x, host)
	if err != nil {
		return policyCheckRow{}, err
	}
	held, err := proxy.MatchHost(c.Root, n, classes[len(classes)-1], x, host)
	if err != nil {
		return policyCheckRow{}, err
	}
	source := repoSource(c, p, root, m.Source)
	row := policyCheckRow{Profile: string(n), Tool: string(t), Allowed: m.Allowed, Source: source, Entry: m.Entry}
	switch {
	case m.Forwarder:
		row.Allowed, row.ForwarderOnly, row.Source, row.Entry = true, true, "", ""
		row.Detail = "only through the key forwarder"
	case m.Allowed && held.Forwarder:
		row.HeldKeyForwarderOnly = true
		row.Detail = fmt.Sprintf("%s: %s; with a held key only through the key forwarder", source, m.Entry)
	case m.Allowed && !held.Allowed:
		row.HeldKeyDenied = true
		row.Detail = fmt.Sprintf("%s: %s; denied with a held key", source, m.Entry)
	case m.Allowed:
		row.Detail = fmt.Sprintf("%s: %s", source, m.Entry)
	default:
		row.Source, row.Entry = "", ""
		row.Detail = fmt.Sprintf("no entry in the %s allowlists of %s sessions", n, t)
		if n == proxy.NetDev && proxy.IsGitHub(host) {
			row.Detail += "; " + proxy.GitHubNote
		}
	}
	return row, nil
}

// mcpRow is the mcp listener's row: which [mcp_server] tables put host on it.
func mcpRow(c *config.Config, p *policy.Policy, host proxy.Host) policyCheckRow {
	if names := p.MCPHostServers()[host]; len(names) > 0 {
		source := filepath.Join(c.ConfigDir, policy.PolicyFile)
		entry := "[mcp_server." + strings.Join(names, "], [mcp_server.") + "]"
		return policyCheckRow{Profile: "mcp", Allowed: true, Source: source, Entry: entry,
			Detail: fmt.Sprintf("%s %s url; only the MCP gateways and the host use this listener", source, entry)}
	}
	return policyCheckRow{Profile: "mcp", Detail: "no [mcp_server] url names it"}
}

type deniedAllowCommand struct {
	host proxy.Host
	net  proxy.NetProfile
	yes  bool
	repo string // --repo as given: the repo whose table gets the host; "" is the global list
	root string // the repo's resolved root, which Exec sets from repo
}

// deniedArgs is `emu denied`'s command line split into its flags and the operands left over.
type deniedArgs struct {
	allow, net, session, repo string
	yes, asJSON, all          bool
	rest                      []string // operands, and --json for parseProxyLog
}

// scanDenied reads --allow, --net, --session, --repo, --yes and --all; everything else, --json included, stays in rest.
func scanDenied(args []string) (deniedArgs, error) {
	var d deniedArgs
	values := map[string]*string{"--allow": &d.allow, "--session": &d.session, "--repo": &d.repo}
	for i := 0; i < len(args); i++ {
		switch dst := values[args[i]]; {
		case dst != nil:
			if i+1 >= len(args) {
				return d, sys.UsageError{Msg: args[i] + " needs a value"}
			}
			i++
			*dst = args[i]
		case args[i] == "--net":
			if _, _, err := netFlag(args, i); err != nil {
				return d, err
			}
			i++
			d.net = args[i]
		case args[i] == "--yes":
			d.yes = true
		case args[i] == "--all":
			d.all = true
		case args[i] == "--json":
			d.asJSON = true
			d.rest = append(d.rest, args[i]) // parseProxyLog reads it
		default:
			d.rest = append(d.rest, args[i])
		}
	}
	if d.allow != "" && d.asJSON {
		return d, sys.UsageError{Msg: "--json applies only to listing denied requests, not --allow"}
	}
	return d, nil
}

// parseDenied parses `emu denied [--session NAME] [--repo PATH] [--all] [N]` and
// `emu denied --allow HOST [--net NET] [--repo PATH] [--yes]`.
func parseDenied(args []string) (Command, error) {
	d, err := scanDenied(args)
	if err != nil {
		return nil, err
	}
	if d.allow == "" {
		return parseDeniedList(d)
	}
	if d.session != "" || d.all {
		return nil, sys.UsageError{Msg: "--session and --all apply only to listing denied requests, not --allow"}
	}
	if len(d.rest) > 0 {
		if _, err := operands(d.rest, 0); err != nil {
			return nil, err
		}
		return nil, sys.UsageError{Msg: "--allow takes no count"}
	}
	h, err := parseHostOperand(d.allow)
	if err != nil {
		return nil, err
	}
	net := cmp.Or(d.net, string(proxy.NetDev))
	return deniedAllowCommand{host: h, net: proxy.NetProfile(net), yes: d.yes, repo: d.repo}, nil
}

// parseDeniedList is the listing form of emu denied.
func parseDeniedList(d deniedArgs) (Command, error) {
	switch {
	case d.net != "":
		return nil, sys.UsageError{Msg: "--net applies only to --allow"}
	case d.yes:
		return nil, sys.UsageError{Msg: "--yes applies only to --allow"}
	}
	log, err := parseLogArgs("TCP_DENIED", d.rest)
	if err != nil {
		return nil, err
	}
	log.session, log.repo, log.hideBackground = d.session, d.repo, !d.all
	return log, nil
}

func (o deniedAllowCommand) Exec(c *config.Config) error {
	var err error
	if o.root, err = resolveRepoFlag(o.repo); err != nil {
		return err
	}
	con := sys.StdConsole()
	con.Out = os.Stdout
	return o.run(c, con, os.Stdout)
}

// run adds the host after asking on con (a terminal) or, with --yes, without asking. It refuses a host every session
// of the profile already reaches (the lists of the shell class, which has no vendor list; with --repo, the repo's
// table too), and with --repo a registry host D-117 keeps off every list or an image registry host the image route
// serves (D-430); without --repo it warns of such a host (D-182). Without a terminal or under --no-input it refuses
// before touching anything, --yes included unless the global unattended_overrides names allow. Its refusals name emu
// policy check, never the override.
func (o deniedAllowCommand) run(c *config.Config, con sys.Console, w io.Writer) error {
	key := policy.AllowKey(o.net)
	path := filepath.Join(c.ConfigDir, policy.PolicyFile)
	p, err := policy.Load(c)
	if err != nil {
		return err
	}
	m, err := proxy.MatchHost(c.Root, o.net, proxy.ClassOf(tool.ToolShell, false), extrasFor(p, o.root), o.host)
	if err != nil {
		return err
	}
	if m.Allowed {
		return sys.Errorf("%s is already allowed on the %s profile (%s: %s); nothing to add", o.host, o.net, repoSource(c, p, o.root, m.Source), m.Entry)
	}
	tableOf := "" // the repo whose table gets the host: a linked worktree's main checkout, unless it has its own (D-240)
	if o.root != "" {
		if proxy.RegistryHost(o.host) {
			return sys.Errorf("%v", proxy.RegistryHostError(o.host))
		}
		tableOf = p.TaskRepo(context.Background(), repo.Path{Root: o.root}).String()
	} else if proxy.RegistryHost(o.host) {
		sys.Say(w, sys.WarnLine, "%s", proxy.RegistryHostWarning(o.host))
	}
	question, doing, review := o.wording(key, path, tableOf)
	if o.yes {
		if err := con.Override("emu denied --allow --yes", p.Unattended("", policy.OverrideAllow), review); err != nil {
			return err
		}
	}
	ok, err := con.Confirm(o.yes, question, doing, review)
	if err != nil {
		return err
	}
	if !ok {
		sys.Say(w, sys.NoteLine, "not added")
		return nil
	}
	if o.root != "" {
		table, err := policy.AddRepoAllowHost(c, tableOf, key, o.host)
		if err != nil {
			return err
		}
		sys.Say(w, sys.StepLine, "added %s to %s of [repo.%q] in %s", o.host, key, table, path)
		sys.Say(w, sys.NoteLine, "no reload needed: new sessions of the repo get it; running ones do not")
		return nil
	}
	if err := policy.AddAllowHost(c, key, o.host); err != nil {
		return err
	}
	sys.Say(w, sys.StepLine, "added %s to %s in %s", o.host, key, path)
	sys.Say(w, sys.NoteLine, "reload the proxy to serve it\n  the restart resets running sessions' open connections\n%s", sys.TryLine("emu reload"))
	return nil
}

// wording is run's question, what a refusal says it was doing and the command that reviews the host, for key in the
// policy file at path. tableOf is the repo whose table gets the host, "" for the global lists.
func (o deniedAllowCommand) wording(key, path, tableOf string) (question, doing, review string) {
	reach := "will be able to reach it."
	if proxy.IsGitHub(o.host) {
		reach = "will be able to reach it, and to push there with any token they find."
	}
	review = fmt.Sprintf("emu policy check %s --net %s", o.host, o.net)
	if tableOf == "" {
		return fmt.Sprintf("Add %s to %s in %s? The sessions on the %s profile %s", o.host, key, path, o.net, reach),
			fmt.Sprintf("adding %s to %s", o.host, key), review
	}
	return fmt.Sprintf("Add %s to %s of the [repo] table of %s in %s? That repo's sessions on the %s profile %s", o.host, key, tableOf, path, o.net, reach),
		fmt.Sprintf("adding %s to %s of %s", o.host, key, tableOf), review + " --repo " + sys.ShellQuote(o.root)
}
