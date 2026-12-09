// swift-tools-version:6.0
// emu-vm: the macOS VM tool behind emu's VM driver (docs/design-vm-driver.md 4.1), and emu-confirm: the owner's
// confirmation of emu land (docs/design-host-tasks.md section 5.6). `just build` builds both into bin/ and signs them
// ad hoc, emu-vm with the virtualization entitlement; `just vm-test` runs the tests.
import PackageDescription

let package = Package(
    name: "emu-vm",
    platforms: [.macOS(.v14)],
    targets: [
        // Everything that does not need Virtualization.framework, so the tests run without booting a VM.
        .target(name: "EmuVMCore"),
        .executableTarget(name: "emu-vm", dependencies: ["EmuVMCore"]),
        // A test helper, never copied or signed by `just build`: run's host wiring around a fake VM, so the tests
        // can kill its parent in each launch shape without booting one.
        .executableTarget(name: "emu-vm-fake", dependencies: ["EmuVMCore"]),
        .testTarget(name: "EmuVMCoreTests", dependencies: ["EmuVMCore", "emu-vm-fake"]),
        // The confirmation's document checks and wording, tested without a window or an authentication prompt.
        .target(name: "EmuConfirmCore"),
        .executableTarget(name: "emu-confirm", dependencies: ["EmuConfirmCore"]),
        .testTarget(name: "EmuConfirmCoreTests", dependencies: ["EmuConfirmCore"]),
    ],
    swiftLanguageModes: [.v5]
)
