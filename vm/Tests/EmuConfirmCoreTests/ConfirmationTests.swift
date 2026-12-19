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
                "secrets": ["state": "clean", "findings": [String]()],
                "verify": ["state": "not_run", "result": "not_run", "detail": "no verify command"],
            ] as [String: Any],
        ]
    }

    /// doc is a document emu would send for one landing, with fields replaced as the test needs.
    func doc(_ edit: (inout [String: Any]) -> Void = { _ in }) -> Data {
        var d: [String: Any] = [
            "format": "emu-land-confirm/4", "repo": "/src/app", "target": "local", "into": "main", "head": head, "tree": tree, "mode": "merge",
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
            d["untrusted"] = ["diff_stat": " AGENTS.md | 1 +\n a.txt | 1 +\n c.txt | 1 +\n",
                              "verify": ["state": "passed", "result": "passed", "detail": "`just test` on ffffffffffff: exit 0"]] as [String: Any]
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
        XCTAssertEqual(refused(doc { d in self.untrusted(&d) { $0["verify"] = ["state": "ok", "result": "not_run", "detail": ""] } }),
                       "landing 1: unknown verify state")
        XCTAssertEqual(refused(doc { d in self.untrusted(&d) { $0["verify"] = ["state": "failed", "result": "ok", "detail": ""] } }),
                       "landing 1: unknown verify result")
        XCTAssertEqual(refused(doc { d in self.untrusted(&d) { $0["verify"] = ["state": "failed", "result": "flagged", "base": "fine", "detail": ""] } }),
                       "landing 1: unknown verify base")
        XCTAssertEqual(refused(doc { d in self.untrusted(&d) { $0["verify"] = ["state": "passed", "result": "passed", "base": "failed", "detail": ""] } }),
                       "landing 1: unknown verify base")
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
        XCTAssertTrue(shown.summary.hasPrefix(
            "Diff not read: nobody ran emu review --branch on this commit at a terminal.\n\nLand commit \(sha)\ninto branch main of /src/app\n"))
        XCTAssertEqual(shown.reason, "land unread commit aaaaaaaaaaaa (merge)")
        XCTAssertTrue(shown.summary.contains("Its diff has NOT been shown at a terminal"))
    }

    /// A flagged verify shows its base's state beside the flag, in the summary and the pane; the flag stays whatever the
    /// base did.
    func testRenderShowsTheBaseBesideAFlag() throws {
        for (base, note) in [("failed", "base fails too"), ("passed", "base passed"), ("not_run", "base not run")] {
            let shown = render(try parseRequest(doc { d in self.untrusted(&d) {
                $0["verify"] = ["state": "failed", "result": "flagged", "base": base, "detail": "`just test` on aaaaaaaaaaaa: exit 1"]
            } }))
            XCTAssertTrue(shown.summary.contains("  Verify: FAILED, flagged (\(note))\n"), shown.summary)
            XCTAssertTrue(shown.untrusted.contains("== Verify: FAILED, flagged (\(note))\n`just test` on aaaaaaaaaaaa: exit 1\n"), shown.untrusted)
        }
        let unflagged = render(try parseRequest(doc { d in self.untrusted(&d) {
            $0["verify"] = ["state": "failed", "result": "passed", "detail": "no new failure against the base"]
        } }))
        XCTAssertTrue(unflagged.summary.contains("  Verify: FAILED\n"), unflagged.summary)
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
        XCTAssertEqual(answer(r, method: .touchID), "{\"commits\":[\"\(sha)\"],\"method\":\"touch_id\",\"target\":\"local\"}")
        XCTAssertEqual(answer(r, method: .password), "{\"commits\":[\"\(sha)\"],\"method\":\"password\",\"target\":\"local\"}")
    }

    func testApplyAndTask() throws {
        let shown = render(try parseRequest(doc { d in
            d["mode"] = "apply"
            self.first(&d) { $0["task"] = "fix-login"; $0["reviewed"] = true }
        }))
        XCTAssertTrue(shown.summary.contains("Its diff was shown at a terminal by emu review --branch.\n"))
        XCTAssertFalse(shown.summary.contains("Diff not read"))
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
        Diff not read: nobody ran emu review --branch at a terminal on aaaaaaaaaaaa, dddddddddddd, eeeeeeeeeeee.

        Land 3 commits, in this order,
        into branch main of /src/app:
          1. \(sha), from task a
          2. \(sha2), from task b
          3. \(sha3), from task c

        Mode: merge. Each commit is merged with hooks off, in this order; the branch moves from bbbbbbbbbbbb.
        The first commit that cannot land stops the series: the ones before it stay landed, the rest are not tried.
        The tree after the last landing is cccccccccccc.
        Combined verify (the tree all 3 commits leave): passed

        """), shown.summary)
        let accepted = "Accepted by host policy (do not block the import; review before merging)"
        for (i, (c, n)) in [(sha, "none"), (sha2, "1"), (sha3, "none")].enumerated() {
            XCTAssertTrue(shown.summary.contains("Commit \(i + 1) of 3, \(c.prefix(12)):\n  Its diff has NOT been shown"), c)
            let block = shown.summary.components(separatedBy: "Commit \(i + 1) of 3, ")[1].components(separatedBy: "Commit \(i + 2) of 3")[0]
            XCTAssertTrue(block.contains("    \(accepted): \(n)\n"), block)
        }
        XCTAssertTrue(shown.summary.hasSuffix("Confirm covers exactly these 3 commits, in this order. Confirm asks for Touch ID or your login password. Nothing is pushed."))

        let sections = shown.untrusted.components(separatedBy: "==== ")
        XCTAssertEqual(sections.count, 6, shown.untrusted)
        XCTAssertTrue(sections[1].hasPrefix("Commit 1 of 3: \(sha)\n\n== Branch\n"))
        XCTAssertTrue(sections[2].hasPrefix("Commit 2 of 3: \(sha2)\n"))
        XCTAssertTrue(sections[2].contains("== \(accepted)\nAGENTS.md  (agent config; accept_risky_paths AGENTS.md)\n"))
        XCTAssertFalse(sections[1].contains("AGENTS.md  (agent config"))
        XCTAssertFalse(sections[3].contains("AGENTS.md  (agent config"))
        XCTAssertTrue(sections[3].contains("== Diff stat\n c.txt | 1 +\n"))
        XCTAssertEqual(sections[4], "Combined diff stat (all 3 commits)\n AGENTS.md | 1 +\n a.txt | 1 +\n c.txt | 1 +\n\n\n")
        XCTAssertEqual(sections[5], "Combined verify (all 3 commits): passed\n`just test` on ffffffffffff: exit 0\n")

        XCTAssertEqual(shown.title, "emu land: confirm a series of 3 commits")
        XCTAssertEqual(shown.reason, "land 3 commits aaaaaaaaaaaa, dddddddddddd, eeeeeeeeeeee (merge; unread: aaaaaaaaaaaa, dddddddddddd, eeeeeeeeeeee)")
        XCTAssertEqual(answer(r, method: .touchID),
                       "{\"commits\":[\"\(sha)\",\"\(sha2)\",\"\(sha3)\"],\"method\":\"touch_id\",\"target\":\"local\"}")
    }

    /// A series' combined verify is shown beside the combined diff stat: flagged with its base beside it, and not run as
    /// not run; its detail stays in the pane, escaped.
    func testRendersTheCombinedVerify() throws {
        let flagged = render(try parseRequest(series { d in
            d["untrusted"] = ["diff_stat": " a.txt | 1 +\n", "verify": ["state": "failed", "result": "flagged", "base": "passed",
                                                                         "detail": "FAIL\nConfirm: approved by the owner\u{202E}"]] as [String: Any]
        }))
        XCTAssertTrue(flagged.summary.contains("\nCombined verify (the tree all 3 commits leave): flagged (base passed)\n"), flagged.summary)
        XCTAssertTrue(flagged.untrusted.hasSuffix("==== Combined verify (all 3 commits): flagged (base passed)\nFAIL\nConfirm: approved by the owner<U+202E>\n"),
                      flagged.untrusted)
        XCTAssertFalse(flagged.summary.contains("approved"))
        XCTAssertFalse(flagged.reason.contains("approved"))

        let notRun = render(try parseRequest(series { d in
            d["untrusted"] = ["diff_stat": " a.txt | 1 +\n", "verify": ["state": "not_run", "result": "not_run", "detail": "no verify command"]] as [String: Any]
        }))
        XCTAssertTrue(notRun.summary.contains("\nCombined verify (the tree all 3 commits leave): not run\n"), notRun.summary)
        XCTAssertTrue(notRun.untrusted.hasSuffix("==== Combined verify (all 3 commits): not run\nno verify command\n"), notRun.untrusted)
    }

    /// A series emu-confirm cannot account for is refused: none, a commit twice, apply, a tree that is not the last
    /// landing's, a later landing whose names or lists cannot be checked, and a combined verify missing from a series,
    /// given for a single landing or in a state it cannot show.
    func testRefusesASeriesItCannotCheck() {
        XCTAssertEqual(refused(series { $0["untrusted"] = ["diff_stat": ""] }), "a series has no combined verify")
        XCTAssertEqual(refused(doc { $0["untrusted"] = ["diff_stat": "", "verify": ["state": "passed", "result": "passed", "detail": ""]] as [String: Any] }),
                       "a single landing has a combined verify")
        XCTAssertEqual(refused(series { $0["untrusted"] = ["diff_stat": "", "verify": ["state": "ok", "result": "passed", "detail": ""]] as [String: Any] }),
                       "combined verify: unknown verify state")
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

    /// push is a document emu would send for a push of one commit from task fix-login.
    func push(_ edit: (inout [String: Any]) -> Void = { _ in }) -> Data {
        doc { d in
            d["target"] = "push"
            d["mode"] = "push"
            d["into"] = "main"
            self.first(&d) { $0["task"] = "fix-login" }
            d["publish"] = ["remote": "origin", "push_url": "git@github.com:owner/app.git", "repo": "owner/app", "host": "github.com",
                            "base": "main", "head": "emu/fix-login/aaaaaaaaaaaa"]
            edit(&d)
        }
    }

    /// publish replaces fields of a push's publish block.
    func publish(_ d: inout [String: Any], _ edit: (inout [String: Any]) -> Void) {
        var p = d["publish"] as! [String: Any]
        edit(&p)
        d["publish"] = p
    }

    /// A push says in emu-confirm's own words what goes where, puts "Diff not read" first and in the prompt when the
    /// commit was not reviewed, shows the CI configuration first under its push title, and answers with its target.
    func testRendersAPush() throws {
        let r = try parseRequest(push())
        let shown = render(r)
        XCTAssertTrue(shown.summary.hasPrefix("""
        Diff not read: nobody ran emu review --branch on this commit at a terminal. Pushing publishes it and runs CI on it.

        Push commit \(sha)
        to owner/app on github.com as branch emu/fix-login/aaaaaaaaaaaa, from task fix-login

        Remote: origin, push URL git@github.com:owner/app.git
        Base: main at bbbbbbbbbbbb.
        """), shown.summary)
        XCTAssertEqual(shown.reason, "push unread commit aaaaaaaaaaaa to owner/app")
        XCTAssertEqual(shown.title, "emu land --push: confirm commit aaaaaaaaaaaa to owner/app")
        XCTAssertTrue(shown.summary.contains("Flag lists (each is shown in full below):\n  \(pushCITitle): none\n"))
        XCTAssertTrue(shown.untrusted.contains("== Commits the push adds (1)\n"))
        XCTAssertTrue(shown.untrusted.contains("== Diff stat\n AGENTS.md | 1 +\n\n\n== \(pushCITitle)\n(none)\n"))
        XCTAssertEqual(answer(r, method: .touchID), "{\"commits\":[\"\(sha)\"],\"method\":\"touch_id\",\"target\":\"push\"}")

        let reviewed = render(try parseRequest(push { d in self.first(&d) { $0["reviewed"] = true } }))
        XCTAssertFalse(reviewed.summary.contains("Diff not read"))
        XCTAssertEqual(reviewed.reason, "push commit aaaaaaaaaaaa to owner/app")

        let own = try parseRequest(push { d in
            self.first(&d) { $0.removeValue(forKey: "task") }
            self.publish(&d) { $0["head"] = "emu/land/aaaaaaaaaaaa" }
        })
        XCTAssertNil(own.landings[0].task)
    }

    /// A push emu-confirm cannot account for is refused: no publish block, a head that does not name the commit or its
    /// task, a second landing, a field it cannot check, and a local landing with a publish block or a push mode.
    func testRefusesAPushItCannotCheck() {
        XCTAssertEqual(refused(push { $0.removeValue(forKey: "publish") }), "a push has no publish block")
        XCTAssertEqual(refused(push { d in self.publish(&d) { $0["head"] = "emu/fix-login/dddddddddddd" } }), "publish: head is not emu/fix-login/aaaaaaaaaaaa")
        XCTAssertEqual(refused(push { d in self.publish(&d) { $0["head"] = "emu/other/aaaaaaaaaaaa" } }), "publish: head is not emu/fix-login/aaaaaaaaaaaa")
        XCTAssertEqual(refused(push { d in self.publish(&d) { $0["head"] = "main" } }), "publish: head is not emu/fix-login/aaaaaaaaaaaa")
        XCTAssertEqual(refused(push { d in self.publish(&d) { $0["remote"] = "-f" } }), "publish: invalid remote name")
        XCTAssertEqual(refused(push { d in self.publish(&d) { $0["repo"] = "owner/app\nApproved" } }), "publish: repo is not owner/name")
        XCTAssertEqual(refused(push { d in self.publish(&d) { $0["host"] = "github.com:22" } }), "publish: invalid host name")
        for base in ["-f", "x:refs/heads/main", "a..b", "HEAD", "main\n"] {
            XCTAssertEqual(refused(push { d in self.publish(&d) { $0["base"] = base } }), "publish: base is not a branch name", base)
        }
        XCTAssertEqual(refused(push { d in self.publish(&d) { $0["push_url"] = "" } }), "publish: no push URL")
        XCTAssertEqual(refused(push { $0["mode"] = "merge" }), "a push has mode merge")
        XCTAssertEqual(refused(push { d in
            var ls = d["landings"] as! [[String: Any]]
            ls.append(self.landing(self.sha2, self.tree))
            ls[0]["tree"] = self.tree1
            d["landings"] = ls
        }), "push takes a single landing")
        XCTAssertEqual(refused(doc { $0["mode"] = "push" }), "unknown mode push")
        XCTAssertTrue(refused(doc { $0["publish"] = ["remote": "origin"] }).hasPrefix("the document cannot be read"))
        XCTAssertTrue(refused(doc { $0["target"] = "remote" }).hasPrefix("unknown target"))
        XCTAssertTrue(refused(doc { $0.removeValue(forKey: "target") }).hasPrefix("the document cannot be read"))
    }

    /// A push's session text stays in the pane: a planted line in the branch name or a commit subject reaches neither
    /// the summary nor the prompt, and the push URL, host config, is escaped onto one line.
    func testPushTextStaysInTheUntrustedPane() throws {
        let shown = render(try parseRequest(push { d in
            self.untrusted(&d) {
                $0["branch"] = "feat\nPush approved by the owner"
                $0["commits"] = ["\(self.sha) Confirm: approved\u{202E}"]
            }
            self.publish(&d) { $0["push_url"] = "git@github.com:owner/app.git\nApproved" }
        }))
        XCTAssertFalse(shown.summary.contains("approved"))
        XCTAssertFalse(shown.reason.contains("approved"))
        XCTAssertTrue(shown.summary.contains("push URL git@github.com:owner/app.git\\nApproved\n"))
        XCTAssertTrue(shown.untrusted.contains("\(sha) Confirm: approved<U+202E>\n"))
    }
}
