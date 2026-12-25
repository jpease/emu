// emu-confirm: the owner's confirmation of an emu land or emu land --push (docs/design/host-tasks.md section 5.6,
// docs/design/pr-landing.md section 6). It shows the document emu passes on stdin in a window, and Confirm passes only
// after LocalAuthentication: Touch ID or the login password, which synthetic input from another process cannot answer.
// `emu-confirm --help` describes it. The parsing, checks and wording are in EmuConfirmCore, where the tests cover them.
import AppKit
import EmuConfirmCore
import Foundation
import LocalAuthentication

func fail(_ msg: String, _ code: Int32) -> Never {
    FileHandle.standardError.write(Data(("emu-confirm: error: " + msg + "\n").utf8))
    exit(code)
}

/// readInput reads stdin to its end, refusing more than maxDocument bytes.
func readInput() -> Data {
    var data = Data()
    while let chunk = try? FileHandle.standardInput.read(upToCount: 1 << 16), !chunk.isEmpty {
        data.append(chunk)
        if data.count > maxDocument {
            fail("the document is larger than \(maxDocument) bytes", ConfirmExit.usage)
        }
    }
    return data
}

/// authenticate asks for Touch ID, or the login password when Touch ID is unavailable or the owner picks the password,
/// and calls done on the main queue with the method that passed, or nil and why not.
func authenticate(reason: String, done: @escaping (AuthMethod?, String) -> Void) {
    let ctx = LAContext()
    ctx.localizedFallbackTitle = "Use Password…"
    var unavailable: NSError?
    guard ctx.canEvaluatePolicy(.deviceOwnerAuthenticationWithBiometrics, error: &unavailable) else {
        return password(reason: reason, done: done)
    }
    ctx.evaluatePolicy(.deviceOwnerAuthenticationWithBiometrics, localizedReason: reason) { ok, err in
        DispatchQueue.main.async {
            if ok {
                return done(.touchID, "")
            }
            if let la = err as? LAError, la.code == .userFallback {
                return password(reason: reason, done: done)
            }
            done(nil, err?.localizedDescription ?? "not authenticated")
        }
    }
}

func password(reason: String, done: @escaping (AuthMethod?, String) -> Void) {
    LAContext().evaluatePolicy(.deviceOwnerAuthentication, localizedReason: reason) { ok, err in
        DispatchQueue.main.async {
            ok ? done(.password, "") : done(nil, err?.localizedDescription ?? "not authenticated")
        }
    }
}

final class Confirmation: NSObject, NSApplicationDelegate, NSWindowDelegate {
    let request: Request
    let shown: Rendered
    var window: NSWindow!
    let status = NSTextField(labelWithString: "")
    var confirm: NSButton!

    init(_ r: Request) {
        request = r
        shown = render(r)
    }

    func applicationDidFinishLaunching(_ note: Notification) {
        window = NSWindow(contentRect: NSRect(x: 0, y: 0, width: 860, height: 720),
                          styleMask: [.titled, .closable, .resizable], backing: .buffered, defer: false)
        window.title = shown.title
        window.delegate = self
        window.level = .floating

        let summary = summaryView()

        let heading = NSTextField(labelWithString: shown.untrustedHeading)
        heading.font = .boldSystemFont(ofSize: 13)
        heading.textColor = .systemRed

        let scroll = NSTextView.scrollableTextView()
        let text = scroll.documentView as! NSTextView
        text.isEditable = false
        text.isRichText = false
        text.font = .monospacedSystemFont(ofSize: 11, weight: .regular)
        text.backgroundColor = NSColor.systemYellow.withAlphaComponent(0.12)
        text.string = shown.untrusted
        scroll.borderType = .lineBorder
        scroll.setContentHuggingPriority(.defaultLow, for: .vertical)

        status.textColor = .systemRed
        let cancel = NSButton(title: "Cancel", target: self, action: #selector(cancelled))
        cancel.keyEquivalent = "\u{1b}"
        // No key equivalent: a stray Return never starts the confirmation.
        confirm = NSButton(title: "Confirm with Touch ID or password…", target: self, action: #selector(confirmed))
        let buttons = NSStackView(views: [status, NSView(), cancel, confirm])
        buttons.orientation = .horizontal

        let stack = NSStackView(views: [summary, heading, scroll, buttons])
        stack.orientation = .vertical
        stack.alignment = .leading
        stack.spacing = 10
        stack.edgeInsets = NSEdgeInsets(top: 16, left: 16, bottom: 16, right: 16)
        for v in [summary, scroll, buttons] {
            v.translatesAutoresizingMaskIntoConstraints = false
            v.widthAnchor.constraint(equalTo: stack.widthAnchor, constant: -32).isActive = true
        }
        window.contentView = stack
        window.center()
        NSApp.activate(ignoringOtherApps: true)
        window.makeKeyAndOrderFront(nil)
    }

    /// summaryView shows emu-confirm's own account: a label for one landing, and for a series, whose account grows
    /// with each commit, a scrolling view of fixed height, so the session's text below keeps its room.
    func summaryView() -> NSView {
        guard request.landings.count > 1 else {
            let label = NSTextField(wrappingLabelWithString: shown.summary)
            label.font = .systemFont(ofSize: 13)
            label.isSelectable = true
            return label
        }
        let scroll = NSTextView.scrollableTextView()
        let text = scroll.documentView as! NSTextView
        text.isEditable = false
        text.isRichText = false
        text.font = .systemFont(ofSize: 13)
        text.drawsBackground = false
        text.string = shown.summary
        scroll.drawsBackground = false
        scroll.heightAnchor.constraint(equalToConstant: 300).isActive = true
        return scroll
    }

    @objc func confirmed() {
        confirm.isEnabled = false
        status.stringValue = ""
        authenticate(reason: shown.reason) { method, why in
            guard let method else {
                self.status.stringValue = "Not confirmed: \(why)"
                self.confirm.isEnabled = true
                return
            }
            print(answer(self.request, method: method))
            fflush(stdout)
            exit(ConfirmExit.confirmed)
        }
    }

    @objc func cancelled() { exit(ConfirmExit.cancelled) }

    func windowWillClose(_ note: Notification) { exit(ConfirmExit.cancelled) }
}

let args = CommandLine.arguments.dropFirst()
if args == ["-h"] || args == ["--help"] || args == ["help"] {
    print(confirmUsage, terminator: "")
    exit(0)
}
if !args.isEmpty {
    FileHandle.standardError.write(Data(confirmUsage.utf8))
    exit(ConfirmExit.usage)
}
let request: Request
do {
    request = try parseRequest(readInput())
} catch {
    fail("\(error)", ConfirmExit.usage)
}
let app = NSApplication.shared
let delegate = Confirmation(request)
app.delegate = delegate
app.setActivationPolicy(.regular)
app.run()
