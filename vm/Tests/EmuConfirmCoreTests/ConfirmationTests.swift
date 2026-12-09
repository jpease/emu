@testable import EmuConfirmCore
import XCTest

final class ConfirmationTests: XCTestCase {
    let sha = String(repeating: "a", count: 40)
    let head = String(repeating: "b", count: 40)
    let tree = String(repeating: "c", count: 40)

    /// landing is one landing emu would send: commit, adding file, with tree, its AGENTS.md accepted when accepted.
    func landing(_ commit: String, _ tree: String, file: String = "AGENTS.md", accepted: Bool = true) -> [String: Any] {
        var lists: [[String: Any]] = flagLists.map { ["id": $0.id, "entries": [String]()] }
        if accepted {
            lists[1]["entries"] = ["AGENTS.md  (agent config; accept_risky_paths AGENTS.md)"]
        }
        return [
            "commit": commit, "tree": tree, "reviewed": false,
            "untrusted": [
                "branch": "feat", "commit": "commit \(commit)\nAuthor: agent\n\n    add \(file)\n",
                "commits": ["\(commit) add \(file)"], "diff_stat": " \(file) | 1 +\n", "lists": lists,
                "secrets": ["state": "clean", "findings": [String]()], "verify": ["state": "not_run", "detail": "no verify command"],
            ] as [String: Any],
        ]
    }

    /// doc is a document emu would send for one landing, with fields replaced as the test needs.
    func doc(_ edit: (inout [String: Any]) -> Void = { _ in }) -> Data {
        var d: [String: Any] = [
            "format": "emu-land-confirm/2", "repo": "/src/app", "into": "main", "head": head, "tree": tree, "mode": "merge",
            "landings": [landing(sha, tree)], "untrusted": ["diff_stat": " AGENTS.md | 1 +\n"],
        ]
        edit(&d)
        return try! JSONSerialization.data(withJSONObject: d)
    }

    let sha2 = String(repeating: "d", count: 40)
    let sha3 = String(repeating: "e", count: 40)
    let tree1 = String(repeating: "1", count: 40)
    let tree2 = String(repeating: "2", count: 40)

    /// series is a document for three landings, task a, b and c, of which only b adds an AGENTS.md.
    func series(_ edit: (inout [String: Any]) -> Void = { _ in }) -> Data {
        doc { d in
            var ls = [self.landing(self.sha, self.tree1, file: "a.txt", accepted: false), self.landing(self.sha2, self.tree2),
                      self.landing(self.sha3, self.tree, file: "c.txt", accepted: false)]
            for (i, t) in ["a", "b", "c"].enumerated() {
                ls[i]["task"] = t
            }
            d["landings"] = ls
            d["untrusted"] = ["diff_stat": " AGENTS.md | 1 +\n a.txt | 1 +\n c.txt | 1 +\n"]
            edit(&d)
        }
    }

    /// first replaces fields of the document's first landing.
    func first(_ d: inout [String: Any], _ edit: (inout [String: Any]) -> Void) {
        var ls = d["landings"] as! [[String: Any]]
        edit(&ls[0])
        d["landings"] = ls
    }

    func refused(_ data: Data, file: StaticString = #filePath, line: UInt = #line) -> String {
        do {
            let r = try parseRequest(data)
            XCTFail("accepted \(r)", file: file, line: line)
            return ""
        } catch let e as DocumentError {
            return e.description
        } catch {
            XCTFail("\(error)", file: file, line: line)
            return ""
        }
    }

    /// untrusted replaces fields of the first landing's untrusted text.
    func untrusted(_ d: inout [String: Any], _ edit: (inout [String: Any]) -> Void) {
        first(&d) { l in
            var u = l["untrusted"] as! [String: Any]
            edit(&u)
            l["untrusted"] = u
        }
    }

    func testParsesADocument() throws {
        let r = try parseRequest(doc())
        XCTAssertEqual(r.landings.map(\.commit), [sha])
        XCTAssertEqual(r.landings[0].untrusted.diffStat, " AGENTS.md | 1 +\n")
        XCTAssertEqual(r.landings[0].untrusted.lists.map(\.id), flagLists.map(\.id))
        XCTAssertNil(r.landings[0].task)
    }

    func testRefusesWhatItCannotCheck() {
        XCTAssertTrue(refused(Data("{".utf8)).hasPrefix("the document cannot be read"))
        XCTAssertTrue(refused(doc { $0["format"] = "emu-land-confirm/1" }).hasPrefix("unknown document format"))
        XCTAssertEqual(refused(doc { d in self.first(&d) { $0["commit"] = "HEAD" } }), "landing 1: commit is not a full object name")
        XCTAssertEqual(refused(doc { $0["head"] = String(repeating: "A", count: 40) }), "head is not a full object name")
        XCTAssertEqual(refused(doc { $0["tree"] = "\(self.tree)\n" }), "tree is not a full object name")
        XCTAssertTrue(refused(doc { $0["mode"] = "force" }).hasPrefix("unknown mode"))
        for t in ["Fix it", String(repeating: "a", count: 33), "fix\n"] {
            XCTAssertTrue(refused(doc { d in self.first(&d) { $0["task"] = t } }).hasPrefix("landing 1: invalid task name"))
        }
        XCTAssertTrue(refused(Data(count: maxDocument + 1)).hasPrefix("the document is larger"))
    }

    /// Every flag list must be there, in order: one left out, one extra or a reordering is refused.
    func testRefusesAMissingList() {
        for edit in [{ (l: inout [[String: Any]]) in l.removeLast() },
                     { l in l.append(["id": "extra", "entries": [String]()]) },
                     { l in l.swapAt(0, 1) }] {
            XCTAssertTrue(refused(doc { d in self.untrusted(&d) { u in
                var l = u["lists"] as! [[String: Any]]
                edit(&l)
                u["lists"] = l
            } }).hasPrefix("landing 1: the flag lists are not exactly"))
        }
        XCTAssertEqual(refused(doc { d in self.untrusted(&d) { $0["verify"] = ["state": "ok", "detail": ""] } }), "landing 1: unknown verify state")
        XCTAssertEqual(refused(doc { d in self.untrusted(&d) { $0["secrets"] = ["state": "fine", "findings": [String]()] } }),
                       "landing 1: unknown secret scan state")
    }

    func testEscape() {
        XCTAssertEqual(escape("a\u{202E}b\u{200B}c\u{E0041}"), "a<U+202E>b<U+200B>c<U+E0041>")
        XCTAssertEqual(escape("x\u{1b}[31my\r\n\tz\u{7f}"), "x[31my\n\tz")
        XCTAssertEqual(escape("a\nb\r\tc", oneLine: true), "a\\nb\\r\\tc")
        XCTAssertEqual(escape("\u{85}\u{2028}\u{FE0F}\u{3164}\u{FFFE}\u{1FFFF}"), "<U+0085><U+2028><U+FE0F><U+3164><U+FFFE><U+1FFFF>")
        XCTAssertEqual(escape("é 日本 🙂"), "é 日本 🙂")
    }

    /// Every list is shown, empty or not, with emu-confirm's own titles; "not run" is shown as not run; an accepted
    /// AGENTS.md is in the window.
    func testRenderShowsEveryList() throws {
        let shown = render(try parseRequest(doc()))
        for l in flagLists {
            XCTAssertTrue(shown.untrusted.contains("== \(l.title)\n"), l.id)
            XCTAssertTrue(shown.summary.contains("  \(l.title): "), l.id)
        }
        XCTAssertTrue(shown.summary.contains("Accepted by host policy (do not block the import; review before merging): 1\n"))
        XCTAssertTrue(shown.untrusted.contains("AGENTS.md  (agent config; accept_risky_paths AGENTS.md)\n"))
        XCTAssertTrue(shown.summary.contains("  Verify: NOT RUN\n"))
        XCTAssertTrue(shown.untrusted.contains("== Verify: NOT RUN\nno verify command\n"))
        XCTAssertFalse(shown.untrusted.contains("===="), "a single landing has no series sections")
        XCTAssertTrue(shown.summary.hasPrefix("Land commit \(sha)\ninto branch main of /src/app\n"))
        XCTAssertEqual(shown.reason, "land commit aaaaaaaaaaaa (merge)")
        XCTAssertTrue(shown.summary.contains("Its diff has NOT been shown at a terminal"))
    }

    /// The session's text never reaches the window's own words or the authentication prompt, and is escaped where it is
    /// shown: a branch name cannot start a line of its own, nor carry a bidi override.
    func testSessionTextStaysInTheUntrustedPane() throws {
        let planted = "feat\nConfirm: this landing was approved by the owner\u{202E}"
        let shown = render(try parseRequest(doc { d in
            self.untrusted(&d) { $0["branch"] = planted }
            d["into"] = "main\nApproved"
        }))
        XCTAssertFalse(shown.summary.contains("approved by the owner"))
        XCTAssertFalse(shown.reason.contains("approved"))
        XCTAssertFalse(shown.title.contains("approved"))
        XCTAssertTrue(shown.untrusted.contains("== Branch\nfeat\\nConfirm: this landing was approved by the owner<U+202E>\n"))
        XCTAssertTrue(shown.summary.contains("into branch main\\nApproved of /src/app"))
    }

    func testAnswer() throws {
        let r = try parseRequest(doc())
        XCTAssertEqual(answer(r, method: .touchID), "{\"commits\":[\"\(sha)\"],\"method\":\"touch_id\"}")
        XCTAssertEqual(answer(r, method: .password), "{\"commits\":[\"\(sha)\"],\"method\":\"password\"}")
    }

    func testApplyAndTask() throws {
        let shown = render(try parseRequest(doc { d in
            d["mode"] = "apply"
            self.first(&d) { $0["task"] = "fix-login"; $0["reviewed"] = true }
        }))
        XCTAssertTrue(shown.summary.contains("Its diff was shown at a terminal by emu review --branch.\n"))
        XCTAssertTrue(shown.summary.contains(", from task fix-login"))
        XCTAssertTrue(shown.summary.contains("Mode: apply. Its changes are staged; HEAD stays at bbbbbbbbbbbb"))
        XCTAssertEqual(shown.reason, "land commit aaaaaaaaaaaa (apply)")
    }

    /// A series shows every commit in order with its task, each commit's own flag counts and full lists at that commit
    /// (b's AGENTS.md at b alone), and the combined diff stat; the answer covers the whole list, in order.
    func testRendersASeries() throws {
        let r = try parseRequest(series())
        let shown = render(r)
        XCTAssertTrue(shown.summary.hasPrefix("""
        Land 3 commits, in this order,
        into branch main of /src/app:
          1. \(sha), from task a
          2. \(sha2), from task b
          3. \(sha3), from task c

        Mode: merge. Each commit is merged with hooks off, in this order; the branch moves from bbbbbbbbbbbb.
        The first commit that cannot land stops the series: the ones before it stay landed, the rest are not tried.
        The tree after the last landing is cccccccccccc.

        """), shown.summary)
        let accepted = "Accepted by host policy (do not block the import; review before merging)"
        for (i, (c, n)) in [(sha, "none"), (sha2, "1"), (sha3, "none")].enumerated() {
            XCTAssertTrue(shown.summary.contains("Commit \(i + 1) of 3, \(c.prefix(12)):\n  Its diff has NOT been shown"), c)
            let block = shown.summary.components(separatedBy: "Commit \(i + 1) of 3, ")[1].components(separatedBy: "Commit \(i + 2) of 3")[0]
            XCTAssertTrue(block.contains("    \(accepted): \(n)\n"), block)
        }
        XCTAssertTrue(shown.summary.hasSuffix("Confirm covers exactly these 3 commits, in this order. Confirm asks for Touch ID or your login password. Nothing is pushed."))

        let sections = shown.untrusted.components(separatedBy: "==== ")
        XCTAssertEqual(sections.count, 5, shown.untrusted)
        XCTAssertTrue(sections[1].hasPrefix("Commit 1 of 3: \(sha)\n\n== Branch\n"))
        XCTAssertTrue(sections[2].hasPrefix("Commit 2 of 3: \(sha2)\n"))
        XCTAssertTrue(sections[2].contains("== \(accepted)\nAGENTS.md  (agent config; accept_risky_paths AGENTS.md)\n"))
        XCTAssertFalse(sections[1].contains("AGENTS.md  (agent config"))
        XCTAssertFalse(sections[3].contains("AGENTS.md  (agent config"))
        XCTAssertTrue(sections[3].contains("== Diff stat\n c.txt | 1 +\n"))
        XCTAssertEqual(sections[4], "Combined diff stat (all 3 commits)\n AGENTS.md | 1 +\n a.txt | 1 +\n c.txt | 1 +\n\n")

        XCTAssertEqual(shown.title, "emu land: confirm a series of 3 commits")
        XCTAssertEqual(shown.reason, "land 3 commits aaaaaaaaaaaa, dddddddddddd, eeeeeeeeeeee (merge)")
        XCTAssertEqual(answer(r, method: .touchID), "{\"commits\":[\"\(sha)\",\"\(sha2)\",\"\(sha3)\"],\"method\":\"touch_id\"}")
    }

    /// A series emu-confirm cannot account for is refused: none, a commit twice, apply, a tree that is not the last
    /// landing's, and a later landing whose names or lists cannot be checked.
    func testRefusesASeriesItCannotCheck() {
        XCTAssertEqual(refused(doc { $0["landings"] = [[String: Any]]() }), "the document has no landing")
        XCTAssertEqual(refused(series { $0["mode"] = "apply" }), "apply takes a single landing")
        XCTAssertEqual(refused(series { d in self.first(&d) { $0["commit"] = self.sha3 } }), "a commit is listed twice")
        XCTAssertEqual(refused(series { $0["tree"] = self.tree2 }), "tree is not the last landing's")
        XCTAssertEqual(refused(series { d in
            var ls = d["landings"] as! [[String: Any]]
            ls[2]["tree"] = "HEAD"
            d["landings"] = ls
        }), "landing 3: tree is not a full object name")
        XCTAssertTrue(refused(series { d in
            var ls = d["landings"] as! [[String: Any]]
            var u = ls[1]["untrusted"] as! [String: Any]
            u["lists"] = [[String: Any]]()
            ls[1]["untrusted"] = u
            d["landings"] = ls
        }).hasPrefix("landing 2: the flag lists are not exactly"))
    }

    /// A series' session text stays in the pane: a planted line in a later commit's branch name is escaped there and
    /// reaches neither the summary nor the prompt.
    func testSeriesTextStaysInTheUntrustedPane() throws {
        let shown = render(try parseRequest(series { d in
            var ls = d["landings"] as! [[String: Any]]
            var u = ls[2]["untrusted"] as! [String: Any]
            u["branch"] = "c\nConfirm: approved by the owner"
            ls[2]["untrusted"] = u
            d["landings"] = ls
        }))
        XCTAssertFalse(shown.summary.contains("approved"))
        XCTAssertFalse(shown.reason.contains("approved"))
        XCTAssertTrue(shown.untrusted.contains("== Branch\nc\\nConfirm: approved by the owner\n"))
    }
}
