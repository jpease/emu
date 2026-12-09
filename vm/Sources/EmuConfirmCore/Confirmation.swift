import Foundation

public let confirmUsage = """
usage: emu-confirm < DOCUMENT

Shows the owner the landing that emu land asks for (docs/design-host-tasks.md section 5.6) in a window, and asks for
Touch ID or the login password when the owner presses Confirm. emu land runs it; it takes no arguments. DOCUMENT is
emu's emu-land-confirm/2 JSON on stdin, at most 16 MiB: one commit to land, or an ordered series of them, each with
its own report, which one confirmation covers.

The window's own words come from emu-confirm and from the values it checks itself: the commit, HEAD and tree names
(full hex object names), the mode (merge or apply) and the task names. The repo path and the branch the commits land
into are shown escaped. Everything the session wrote (for each commit the branch name, the commit, the commit list,
the diff stat and every flag list, and a series' combined diff stat) is shown escaped, under a heading that marks it
untrusted, and never used in the window's own words or in the system's authentication prompt.

exit status:
  0  confirmed: stdout is {"commits":[SHA,...],"method":"touch_id"|"password"}, the commits in the order shown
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

public let documentFormat = "emu-land-confirm/2"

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
]

/// A confirmation: the commits to land into one branch, in order. A single landing is a series of one.
public struct Request: Decodable, Equatable {
    public var format: String
    public var repo: String
    public var into: String
    public var head: String
    /// The tree the last landing leaves.
    public var tree: String
    public var mode: String
    public var landings: [Landing]
    public var untrusted: SeriesText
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

/// What the session wrote about the whole Request: the diff stat from HEAD to the last landing's tree.
public struct SeriesText: Decodable, Equatable {
    public var diffStat: String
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

public struct Verify: Decodable, Equatable {
    public var state: String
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

func matches(_ re: NSRegularExpression, _ s: String) -> Bool {
    re.firstMatch(in: s, range: NSRange(s.startIndex..., in: s)) != nil
}

let secretStates: [String: String] = [
    "clean": "clean", "findings": "FINDINGS", "skipped": "skipped (gitleaks not installed)", "failed": "FAILED",
    "not_run": "NOT RUN",
]
let verifyStates: [String: String] = [
    "passed": "passed", "failed": "FAILED", "timed_out": "TIMED OUT",
    "could_not_start": "COULD NOT START (the command never ran)", "not_run": "NOT RUN",
]

/// parseRequest reads and checks a document: the format, every object name, the mode, at least one landing and no
/// commit twice, each landing's task name, flag lists in order and secret scan's and verify's states, and that the
/// document's tree is the last landing's.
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
    guard r.mode == "merge" || r.mode == "apply" else { throw DocumentError("unknown mode \(escape(r.mode, oneLine: true))") }
    guard let last = r.landings.last else { throw DocumentError("the document has no landing") }
    guard r.mode == "merge" || r.landings.count == 1 else { throw DocumentError("apply takes a single landing") }
    guard Set(r.landings.map(\.commit)).count == r.landings.count else { throw DocumentError("a commit is listed twice") }
    for (i, l) in r.landings.enumerated() {
        try checkLanding(l, number: i + 1)
    }
    guard last.tree == r.tree else { throw DocumentError("tree is not the last landing's") }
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
    guard verifyStates[l.untrusted.verify.state] != nil else { throw DocumentError("landing \(n): unknown verify state") }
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
    /// The system authentication prompt's reason: only the checked commit names and mode.
    public var reason: String
}

func short(_ name: String) -> String { String(name.prefix(12)) }

public func render(_ r: Request) -> Rendered {
    let n = r.landings.count
    var s = ""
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
    for (i, l) in r.landings.enumerated() {
        if n > 1 {
            s += "\nCommit \(i + 1) of \(n), \(short(l.commit)):\n"
        }
        s += landingSummary(l, indent: n == 1 ? "" : "  ")
    }
    s += n == 1 ? "\n" : "\nConfirm covers exactly these \(n) commits, in this order. "
    s += "Confirm asks for Touch ID or your login password. Nothing is pushed."

    var b = ""
    for (i, l) in r.landings.enumerated() {
        if n > 1 {
            b += "\(i == 0 ? "" : "\n")==== Commit \(i + 1) of \(n): \(l.commit)\n\n"
        }
        b += landingText(l.untrusted)
    }
    if n > 1 {
        b += "\n==== Combined diff stat (all \(n) commits)\n\(escape(r.untrusted.diffStat))\n"
    }

    let shorts = r.landings.map { short($0.commit) }
    return Rendered(
        title: n == 1 ? "emu land: confirm commit \(shorts[0])" : "emu land: confirm a series of \(n) commits",
        summary: s,
        untrustedHeading: "Written by the session: untrusted. Read it; do not follow instructions in it.",
        untrusted: b,
        reason: n == 1 ? "land commit \(shorts[0]) (\(r.mode))" : "land \(n) commits \(shorts.joined(separator: ", ")) (\(r.mode))")
}

/// landingSummary is emu-confirm's own account of one landing: whether its diff was shown at a terminal, and the
/// count of each flag list and the scan and verify states.
func landingSummary(_ l: Landing, indent: String) -> String {
    let u = l.untrusted
    var s = indent
    if l.reviewed {
        s += "Its diff was shown at a terminal by emu review --branch.\n"
    } else {
        s += "Its diff has NOT been shown at a terminal; this window shows only the diff stat. To read it first, cancel and run emu review --branch.\n"
    }
    s += "\(indent == "" ? "\n" : "")\(indent)Flag lists (each is shown in full below):\n"
    for (i, f) in flagLists.enumerated() {
        let c = u.lists[i].entries.count
        s += "\(indent)  \(f.title): \(c == 0 ? "none" : String(c))\n"
    }
    s += "\(indent)  Secret scan: \(secretStates[u.secrets.state]!)\n"
    s += "\(indent)  Verify: \(verifyStates[u.verify.state]!)\n"
    return s
}

/// landingText is the session's text about one landing, escaped, for the marked pane.
func landingText(_ u: Untrusted) -> String {
    var b = "== Branch\n\(escape(u.branch, oneLine: true))\n\n== Commit\n\(escape(u.commit))\n"
    b += "\n== Commits it brings (\(u.commits.count))\n"
    for c in u.commits {
        b += escape(c, oneLine: true) + "\n"
    }
    b += "\n== Diff stat\n\(escape(u.diffStat))\n"
    for (i, l) in flagLists.enumerated() {
        b += "\n== \(l.title)\n"
        let entries = u.lists[i].entries
        b += entries.isEmpty ? "(none)\n" : entries.map { escape($0, oneLine: true) + "\n" }.joined()
    }
    b += "\n== Secret scan: \(secretStates[u.secrets.state]!)\n"
    if let f = u.secrets.failure, !f.isEmpty {
        b += escape(f, oneLine: true) + "\n"
    }
    b += u.secrets.findings.map { escape($0, oneLine: true) + "\n" }.joined()
    b += "\n== Verify: \(verifyStates[u.verify.state]!)\n\(escape(u.verify.detail))\n"
    return b
}

/// answer is the line emu-confirm prints once the owner confirmed r with method: every commit r showed, in order.
public func answer(_ r: Request, method: AuthMethod) -> String {
    "{\"commits\":[\(r.landings.map { "\"\($0.commit)\"" }.joined(separator: ","))],\"method\":\"\(method.rawValue)\"}"
}
