import Foundation

public let confirmUsage = """
usage: emu-confirm < DOCUMENT

Shows the owner the landing that emu land asks for (docs/design/host-tasks.md section 5.6), or the push that emu land
--push asks for (docs/design/pr-landing.md section 6), in a window, and asks for Touch ID or the login password when
the owner presses Confirm. emu land runs it; it takes no arguments. DOCUMENT is emu's emu-land-confirm/4 JSON on
stdin, at most 16 MiB: one commit to land, or an ordered series of them, each with its own report, which one
confirmation covers (target local); or one commit to push to the owner's remote (target push). A series also carries
the verify result of the tree all its commits leave.

The window's own words come from emu-confirm and from the values it checks itself: the commit, HEAD and tree names
(full hex object names), the target and mode, the task names, and for a push the remote name, the GitHub repository
and host, the base branch and the remote branch emu names (emu/<task>/<sha12>, which must match the commit). The repo
path, the branch the commits land into and a push's URL are shown escaped. Everything the session wrote (for each
commit the branch name, the commit, the commit list, the diff stat, every flag list and the verify detail, and a
series' combined diff stat and combined verify detail) is shown escaped, under a heading that marks it untrusted, and
never used in the window's own words or in the system's authentication prompt. When emu review --branch did not show
a commit at a terminal, the window's first line and the authentication prompt say the diff was not read.

exit status:
  0  confirmed: stdout is {"commits":[SHA,...],"method":"touch_id"|"password","target":"local"|"push"}, the commits
     in the order shown
  1  cancelled: Cancel pressed or the window closed
  2  usage error, or a document emu-confirm does not accept

"""

public enum ConfirmExit {
    public static let confirmed: Int32 = 0
    public static let cancelled: Int32 = 1
    public static let usage: Int32 = 2
}

/// The largest document emu-confirm reads.
public let maxDocument = 16 << 20

public let documentFormat = "emu-land-confirm/4"

/// A document emu-confirm refuses; main prints it with exit status 2.
public struct DocumentError: Error, Equatable, CustomStringConvertible {
    public let description: String
    public init(_ d: String) { description = d }
}

/// The import report's lists, in the order emu sends them and the window shows them, with emu-confirm's own titles.
/// A document must carry each of them, empty or not, so none can be left out of the window.
public let flagLists: [(id: String, title: String)] = [
    ("hooks_and_agent_config", "Hooks and agent config (run on commit, merge or agent start)"),
    ("accepted_by_host_policy", "Accepted by host policy (do not block the import; review before merging)"),
    ("review_before_building", "Review before building (executes on the host)"),
    ("hidden_characters", "Hidden or bidi characters (not visible in a diff)"),
    ("large_files", "Large files (fill the disk when checked out)"),
    ("ci_config", "CI configuration (runs in CI once pushed)"),
    ("closes_issues", "Closes issues when merged (closing keywords in the commit messages)"),
]

/// The title the CI configuration list has in a push's window, where it is shown first: the push runs it.
public let pushCITitle = "Runs in CI with the repository's secrets when pushed"

/// A confirmation: the commits to land into one branch, in order, or one commit to push. A single landing is a
/// series of one.
public struct Request: Decodable, Equatable {
    public var format: String
    public var repo: String
    /// local (land into the checked-out branch) or push (to the remote publish names).
    public var target: String
    public var into: String
    public var head: String
    /// The tree the last landing leaves; a push's commit's tree.
    public var tree: String
    public var mode: String
    /// Where a push sends its commit; absent for a local landing.
    public var publish: Publish?
    public var landings: [Landing]
    public var untrusted: SeriesText
}

/// Where a push goes: the host's and emu's values, each checked or shown escaped.
public struct Publish: Decodable, Equatable {
    public var remote: String
    public var pushUrl: String
    public var repo: String
    public var host: String
    public var base: String
    public var head: String
}

/// One commit of a Request, with the tree the branch has once it landed on the ones before it.
public struct Landing: Decodable, Equatable {
    public var commit: String
    public var tree: String
    public var task: String?
    /// emu review --branch showed this commit's diff at a terminal (emu's own record).
    public var reviewed: Bool
    public var untrusted: Untrusted
}

/// What the session wrote about the whole Request: the diff stat from HEAD to the last landing's tree and, for a series
/// of two or more, the verify result of that tree (absent for a single landing).
public struct SeriesText: Decodable, Equatable {
    public var diffStat: String
    public var verify: Verify?
}

/// What the session wrote about one landing, as emu sends it: display text only.
public struct Untrusted: Decodable, Equatable {
    public var branch: String
    public var commit: String
    public var commits: [String]
    public var diffStat: String
    public var lists: [FlagList]
    public var secrets: Secrets
    public var verify: Verify
}

public struct FlagList: Decodable, Equatable {
    public var id: String
    public var entries: [String]
}

public struct Secrets: Decodable, Equatable {
    public var state: String
    public var failure: String?
    public var findings: [String]
}

/// A verify result: state as emu review names it, result (passed, flagged or not_run) whether it flags the commit,
/// base the base's state beside a flagged result (absent otherwise), and detail the session's text about it.
public struct Verify: Decodable, Equatable {
    public var state: String
    public var result: String
    public var base: String?
    public var detail: String
}

/// How the owner authenticated, as emu records it.
public enum AuthMethod: String {
    case touchID = "touch_id"
    case password
}

// \A and \z, not ^ and $: $ also matches before a final newline.
let objectName = try! NSRegularExpression(pattern: #"\A([0-9a-f]{40}|[0-9a-f]{64})\z"#)
let taskName = try! NSRegularExpression(pattern: #"\A[a-z0-9]+(-[a-z0-9]+)*\z"#)
let remoteName = try! NSRegularExpression(pattern: #"\A[A-Za-z0-9][A-Za-z0-9._-]{0,99}\z"#)
let repoName = try! NSRegularExpression(pattern: #"\A[A-Za-z0-9][A-Za-z0-9-]{0,38}/[A-Za-z0-9._-]{1,100}\z"#)
let hostName = try! NSRegularExpression(pattern: #"\A[a-z0-9]([a-z0-9.-]{0,251}[a-z0-9])?\z"#)

func matches(_ re: NSRegularExpression, _ s: String) -> Bool {
    re.firstMatch(in: s, range: NSRange(s.startIndex..., in: s)) != nil
}

/// isBranchName applies git-check-ref-format's rules for a branch name, as emu's repo.ParseBranchName does: no control
/// character, space or any of ~^:?*[\, no "..", "//" or "@{", no leading "-" or "/", no trailing "/" or ".", no
/// component starting with "." or ending in ".lock", and not "HEAD" or "@".
func isBranchName(_ s: String) -> Bool {
    if s.isEmpty || s == "HEAD" || s == "@" || s.hasPrefix("-") || s.hasPrefix("/") || s.hasSuffix("/") || s.hasSuffix(".") {
        return false
    }
    if s.contains("..") || s.contains("//") || s.contains("@{") {
        return false
    }
    for u in s.unicodeScalars where u.value < 0x20 || u.value == 0x7f || " ~^:?*[\\".unicodeScalars.contains(u) {
        return false
    }
    return !s.split(separator: "/", omittingEmptySubsequences: false).contains { $0.hasPrefix(".") || $0.hasSuffix(".lock") }
}

let secretStates: [String: String] = [
    "clean": "clean", "findings": "FINDINGS", "skipped": "skipped (gitleaks not installed)", "failed": "FAILED",
    "not_run": "NOT RUN",
]
let verifyStates: [String: String] = [
    "passed": "passed", "failed": "FAILED", "timed_out": "TIMED OUT",
    "could_not_start": "COULD NOT START (the command never ran)", "not_run": "NOT RUN",
]
let verifyResults: [String: String] = ["passed": "passed", "flagged": "flagged", "not_run": "not run"]
/// baseNotes are a base's states as shown beside a flagged result. The base never clears the flag.
let baseNotes: [String: String] = [
    "passed": "base passed", "failed": "base fails too", "timed_out": "base timed out",
    "could_not_start": "base could not start", "not_run": "base not run",
]

/// checkVerify checks a verify result's state, result and base, naming what (a landing, the combined verify) in a
/// refusal.
func checkVerify(_ v: Verify, _ what: String) throws {
    guard verifyStates[v.state] != nil else { throw DocumentError("\(what): unknown verify state") }
    guard verifyResults[v.result] != nil else { throw DocumentError("\(what): unknown verify result") }
    if let b = v.base {
        guard v.result == "flagged", baseNotes[b] != nil else { throw DocumentError("\(what): unknown verify base") }
    }
}

/// baseSuffix is " (base ...)" beside a flagged result, "" for any other.
func baseSuffix(_ v: Verify) -> String {
    guard v.result == "flagged", let b = v.base, let note = baseNotes[b] else { return "" }
    return " (\(note))"
}

/// flagNote is ", flagged" with the base beside it for a flagged result, "" for any other.
func flagNote(_ v: Verify) -> String {
    v.result == "flagged" ? ", flagged" + baseSuffix(v) : ""
}

/// combinedLine is a series' combined verify in emu-confirm's words: passed, flagged (with the base beside it) or not run.
func combinedLine(_ v: Verify) -> String {
    verifyResults[v.result]! + baseSuffix(v)
}

/// parseRequest reads and checks a document: the format, the target and mode, every object name, at least one landing
/// and no commit twice, each landing's task name, flag lists in order and secret scan's and verify's states, results
/// and bases, that the document's tree is the last landing's, and a combined verify exactly for a series; for a push, a
/// single landing and every field of publish, whose head must name the commit.
public func parseRequest(_ data: Data) throws -> Request {
    if data.count > maxDocument {
        throw DocumentError("the document is larger than \(maxDocument) bytes")
    }
    let dec = JSONDecoder()
    dec.keyDecodingStrategy = .convertFromSnakeCase
    let r: Request
    do {
        r = try dec.decode(Request.self, from: data)
    } catch {
        throw DocumentError("the document cannot be read: \(error)")
    }
    guard r.format == documentFormat else { throw DocumentError("unknown document format \(escape(r.format, oneLine: true))") }
    for (name, value) in [("head", r.head), ("tree", r.tree)] where !matches(objectName, value) {
        throw DocumentError("\(name) is not a full object name")
    }
    switch r.target {
    case "local":
        guard r.mode == "merge" || r.mode == "apply" else { throw DocumentError("unknown mode \(escape(r.mode, oneLine: true))") }
        guard r.publish == nil else { throw DocumentError("a local landing has a publish block") }
    case "push":
        guard r.mode == "push" else { throw DocumentError("a push has mode \(escape(r.mode, oneLine: true))") }
    default:
        throw DocumentError("unknown target \(escape(r.target, oneLine: true))")
    }
    guard let last = r.landings.last else { throw DocumentError("the document has no landing") }
    guard r.mode == "merge" || r.landings.count == 1 else { throw DocumentError("\(r.mode) takes a single landing") }
    guard Set(r.landings.map(\.commit)).count == r.landings.count else { throw DocumentError("a commit is listed twice") }
    for (i, l) in r.landings.enumerated() {
        try checkLanding(l, number: i + 1)
    }
    guard last.tree == r.tree else { throw DocumentError("tree is not the last landing's") }
    switch (r.landings.count > 1, r.untrusted.verify) {
    case (true, nil):
        throw DocumentError("a series has no combined verify")
    case (false, .some):
        throw DocumentError("a single landing has a combined verify")
    case (_, let v?):
        try checkVerify(v, "combined verify")
    default:
        break
    }
    if r.target == "push" {
        try checkPublish(r.publish, last)
    }
    return r
}

func checkLanding(_ l: Landing, number n: Int) throws {
    for (name, value) in [("commit", l.commit), ("tree", l.tree)] where !matches(objectName, value) {
        throw DocumentError("landing \(n): \(name) is not a full object name")
    }
    if let t = l.task, t.count > 32 || !matches(taskName, t) {
        throw DocumentError("landing \(n): invalid task name \(escape(t, oneLine: true))")
    }
    guard l.untrusted.lists.map(\.id) == flagLists.map(\.id) else {
        throw DocumentError("landing \(n): the flag lists are not exactly \(flagLists.map(\.id).joined(separator: ", "))")
    }
    guard secretStates[l.untrusted.secrets.state] != nil else { throw DocumentError("landing \(n): unknown secret scan state") }
    try checkVerify(l.untrusted.verify, "landing \(n)")
}

/// pushHead is the remote branch emu names for a push of l: emu/<task>/<sha12>, or emu/land/<sha12> without a task.
func pushHead(_ l: Landing) -> String { "emu/\(l.task ?? "land")/\(short(l.commit))" }

func checkPublish(_ p: Publish?, _ l: Landing) throws {
    guard let p else { throw DocumentError("a push has no publish block") }
    guard matches(remoteName, p.remote), !p.remote.contains("..") else { throw DocumentError("publish: invalid remote name") }
    let name = p.repo.split(separator: "/", maxSplits: 1).last.map(String.init) ?? ""
    guard matches(repoName, p.repo), name != ".", name != ".." else { throw DocumentError("publish: repo is not owner/name") }
    guard matches(hostName, p.host), p.host.contains(".") else { throw DocumentError("publish: invalid host name") }
    guard isBranchName(p.base) else { throw DocumentError("publish: base is not a branch name") }
    guard p.head == pushHead(l) else { throw DocumentError("publish: head is not \(pushHead(l))") }
    guard !p.pushUrl.isEmpty else { throw DocumentError("publish: no push URL") }
}

/// shownAsCodePoint is the scalars emu's own sanitizer (sys.ShownAsCodePoint) writes as <U+XXXX>: C1 controls, format
/// characters (bidi controls, zero-width characters, the tag block, ...), the line and paragraph separators, variation
/// selectors, the blank fillers, U+034F, U+180E and noncharacters.
func shownAsCodePoint(_ u: Unicode.Scalar) -> Bool {
    let v = u.value
    switch v {
    case 0x80...0x9f, 0x2028, 0x2029, 0xe0000...0xe007f, 0xfe00...0xfe0f, 0xe0100...0xe01ef, 0x115f, 0x1160, 0x3164,
         0xffa0, 0x034f, 0x180e, 0xfdd0...0xfdef:
        return true
    default:
        return u.properties.generalCategory == .format || v & 0xfffe == 0xfffe
    }
}

/// escape is s as the window shows text it did not write: other C0 controls and DEL dropped, the invisible scalars
/// above as <U+XXXX>. oneLine shows a newline, carriage return or tab as \n, \r or \t, so the text cannot start a line
/// of its own.
public func escape(_ s: String, oneLine: Bool = false) -> String {
    var out = ""
    for u in s.unicodeScalars {
        switch u.value {
        case 0x0a where oneLine: out += "\\n"
        case 0x0d where oneLine: out += "\\r"
        case 0x09 where oneLine: out += "\\t"
        case 0x09, 0x0a: out.unicodeScalars.append(u)
        case 0x00...0x1f, 0x7f: break
        case _ where shownAsCodePoint(u): out += String(format: "<U+%04X>", u.value)
        default: out.unicodeScalars.append(u)
        }
    }
    return out
}

/// What the window shows: title, summary and reason are emu-confirm's own words around values it checked or escaped;
/// untrusted is the session's text, escaped, for the marked pane.
public struct Rendered: Equatable {
    public var title: String
    public var summary: String
    public var untrustedHeading: String
    public var untrusted: String
    /// The system authentication prompt's reason: only the checked commit names, mode and push repository.
    public var reason: String
}

func short(_ name: String) -> String { String(name.prefix(12)) }

/// listOrder is the flag lists as the window shows them, by index into flagLists, with their titles: for a push the CI
/// configuration list comes first, under pushCITitle.
func listOrder(push: Bool) -> [(index: Int, title: String)] {
    let all = flagLists.enumerated().map { (index: $0.offset, title: $0.element.title) }
    guard push, let ci = all.firstIndex(where: { flagLists[$0.index].id == "ci_config" }) else { return all }
    var rest = all
    rest.remove(at: ci)
    return [(index: all[ci].index, title: pushCITitle)] + rest
}

/// diffNotRead is the window's first line when a commit's diff was not shown at a terminal, "" when every one was.
func diffNotRead(_ r: Request) -> String {
    let unread = r.landings.filter { !$0.reviewed }
    if unread.isEmpty {
        return ""
    }
    if r.target == "push" {
        return "Diff not read: nobody ran emu review --branch on this commit at a terminal. Pushing publishes it and runs CI on it.\n\n"
    }
    if r.landings.count == 1 {
        return "Diff not read: nobody ran emu review --branch on this commit at a terminal.\n\n"
    }
    return "Diff not read: nobody ran emu review --branch at a terminal on \(unread.map { short($0.commit) }.joined(separator: ", ")).\n\n"
}

public func render(_ r: Request) -> Rendered {
    if r.target == "push", let p = r.publish {
        return renderPush(r, p)
    }
    let n = r.landings.count
    var s = diffNotRead(r)
    if n == 1 {
        let l = r.landings[0]
        s += "Land commit \(l.commit)\n"
        s += "into branch \(escape(r.into, oneLine: true)) of \(escape(r.repo, oneLine: true))"
        if let t = l.task {
            s += ", from task \(t)"
        }
        s += "\n\n"
    } else {
        s += "Land \(n) commits, in this order,\n"
        s += "into branch \(escape(r.into, oneLine: true)) of \(escape(r.repo, oneLine: true)):\n"
        for (i, l) in r.landings.enumerated() {
            s += "  \(i + 1). \(l.commit)\(l.task.map { ", from task \($0)" } ?? "")\n"
        }
        s += "\n"
    }
    if r.mode == "merge" && n == 1 {
        s += "Mode: merge. The commit is merged with hooks off; the branch moves from \(short(r.head)).\n"
    } else if r.mode == "merge" {
        s += "Mode: merge. Each commit is merged with hooks off, in this order; the branch moves from \(short(r.head)).\n"
        s += "The first commit that cannot land stops the series: the ones before it stay landed, the rest are not tried.\n"
    } else {
        s += "Mode: apply. Its changes are staged; HEAD stays at \(short(r.head)) and you commit them.\n"
    }
    s += "The tree after \(n == 1 ? "landing" : "the last landing") is \(short(r.tree)).\n"
    if let v = r.untrusted.verify {
        s += "Combined verify (the tree all \(n) commits leave): \(combinedLine(v))\n"
    }
    for (i, l) in r.landings.enumerated() {
        if n > 1 {
            s += "\nCommit \(i + 1) of \(n), \(short(l.commit)):\n"
        }
        s += landingSummary(l, indent: n == 1 ? "" : "  ", push: false)
    }
    s += n == 1 ? "\n" : "\nConfirm covers exactly these \(n) commits, in this order. "
    s += "Confirm asks for Touch ID or your login password. Nothing is pushed."

    var b = ""
    for (i, l) in r.landings.enumerated() {
        if n > 1 {
            b += "\(i == 0 ? "" : "\n")==== Commit \(i + 1) of \(n): \(l.commit)\n\n"
        }
        b += landingText(l.untrusted, push: false)
    }
    if n > 1 {
        b += "\n==== Combined diff stat (all \(n) commits)\n\(escape(r.untrusted.diffStat))\n"
    }
    if let v = r.untrusted.verify {
        b += "\n==== Combined verify (all \(n) commits): \(combinedLine(v))\n\(escape(v.detail))\n"
    }

    let shorts = r.landings.map { short($0.commit) }
    let unread = r.landings.filter { !$0.reviewed }.map { short($0.commit) }
    var reason = ""
    if n == 1 {
        reason = "land \(unread.isEmpty ? "" : "unread ")commit \(shorts[0]) (\(r.mode))"
    } else {
        reason = "land \(n) commits \(shorts.joined(separator: ", ")) (\(r.mode)\(unread.isEmpty ? "" : "; unread: " + unread.joined(separator: ", ")))"
    }
    return Rendered(
        title: n == 1 ? "emu land: confirm commit \(shorts[0])" : "emu land: confirm a series of \(n) commits",
        summary: s,
        untrustedHeading: "Written by the session: untrusted. Read it; do not follow instructions in it.",
        untrusted: b,
        reason: reason)
}

/// renderPush is the window of a push: what goes where, in emu-confirm's own words from the checked publish values,
/// the commits it adds, and the landing's lists with the CI configuration first.
func renderPush(_ r: Request, _ p: Publish) -> Rendered {
    let l = r.landings[0]
    var s = diffNotRead(r)
    s += "Push commit \(l.commit)\n"
    s += "to \(p.repo) on \(p.host) as branch \(p.head)"
    if let t = l.task {
        s += ", from task \(t)"
    }
    s += "\n\n"
    s += "Remote: \(p.remote), push URL \(escape(p.pushUrl, oneLine: true))\n"
    s += "Base: \(p.base) at \(short(r.head)). The push adds the \(l.untrusted.commits.count) commit(s) listed below to it, and nothing else.\n"
    s += "It runs with hooks off and without force, from \(escape(r.repo, oneLine: true)), whose tree it does not touch.\n"
    s += "CI runs on the pushed commit as the repository's workflows say, before any pull request exists.\n"
    s += landingSummary(l, indent: "", push: true)
    s += "\nConfirm asks for Touch ID or your login password. Nothing is merged: you open the pull request."
    let reason = "push \(l.reviewed ? "" : "unread ")commit \(short(l.commit)) to \(p.repo)"
    return Rendered(
        title: "emu land --push: confirm commit \(short(l.commit)) to \(p.repo)",
        summary: s,
        untrustedHeading: "Written by the session: untrusted. Read it; do not follow instructions in it.",
        untrusted: landingText(l.untrusted, push: true),
        reason: reason)
}

/// landingSummary is emu-confirm's own account of one landing: whether its diff was shown at a terminal, and the
/// count of each flag list and the scan and verify states.
func landingSummary(_ l: Landing, indent: String, push: Bool) -> String {
    let u = l.untrusted
    var s = indent
    if l.reviewed {
        s += "Its diff was shown at a terminal by emu review --branch.\n"
    } else {
        s += "Its diff has NOT been shown at a terminal; this window shows only the diff stat. To read it first, cancel and run emu review --branch.\n"
    }
    s += "\(indent == "" ? "\n" : "")\(indent)Flag lists (each is shown in full below):\n"
    for (i, title) in listOrder(push: push) {
        let c = u.lists[i].entries.count
        s += "\(indent)  \(title): \(c == 0 ? "none" : String(c))\n"
    }
    s += "\(indent)  Secret scan: \(secretStates[u.secrets.state]!)\n"
    s += "\(indent)  Verify: \(verifyStates[u.verify.state]!)\(flagNote(u.verify))\n"
    return s
}

/// landingText is the session's text about one landing, escaped, for the marked pane.
func landingText(_ u: Untrusted, push: Bool) -> String {
    var b = "== Branch\n\(escape(u.branch, oneLine: true))\n\n== Commit\n\(escape(u.commit))\n"
    b += push ? "\n== Commits the push adds (\(u.commits.count))\n" : "\n== Commits it brings (\(u.commits.count))\n"
    for c in u.commits {
        b += escape(c, oneLine: true) + "\n"
    }
    b += "\n== Diff stat\n\(escape(u.diffStat))\n"
    for (i, title) in listOrder(push: push) {
        b += "\n== \(title)\n"
        let entries = u.lists[i].entries
        b += entries.isEmpty ? "(none)\n" : entries.map { escape($0, oneLine: true) + "\n" }.joined()
    }
    b += "\n== Secret scan: \(secretStates[u.secrets.state]!)\n"
    if let f = u.secrets.failure, !f.isEmpty {
        b += escape(f, oneLine: true) + "\n"
    }
    b += u.secrets.findings.map { escape($0, oneLine: true) + "\n" }.joined()
    b += "\n== Verify: \(verifyStates[u.verify.state]!)\(flagNote(u.verify))\n\(escape(u.verify.detail))\n"
    return b
}

/// answer is the line emu-confirm prints once the owner confirmed r with method: every commit r showed, in order, and
/// r's target, so emu acts only on what the window said it would do.
public func answer(_ r: Request, method: AuthMethod) -> String {
    "{\"commits\":[\(r.landings.map { "\"\($0.commit)\"" }.joined(separator: ","))],\"method\":\"\(method.rawValue)\",\"target\":\"\(r.target)\"}"
}
