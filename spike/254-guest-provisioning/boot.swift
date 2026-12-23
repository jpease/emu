// Spike #254: boots a macOS bundle made by `emu-vm install` with no window, and on its first boot hands Setup
// Assistant an account through VZMacGuestProvisioningOptions (macOS 27 host and guest).
//   boot BUNDLE CPUS MEM_GB SECONDS [--provision USER]
// With --provision the account's password is the first line of stdin. The VM is stopped by force after SECONDS or on
// SIGTERM. Exit 0: the guest shut down; 3: the time bound; 5: SIGTERM; 1: error.
import Foundation
import Virtualization

func say(_ s: String) { FileHandle.standardError.write(Data("boot: \(s)\n".utf8)) }
func die(_ s: String) -> Never { say(s); exit(1) }

let a = CommandLine.arguments
guard a.count >= 5, let cpus = Int(a[2]), let mem = UInt64(a[3]), let limit = Double(a[4]), cpus <= 4, mem <= 8 else {
    die("usage: boot BUNDLE CPUS(<=4) MEM_GB(<=8) SECONDS [--provision USER]")
}
let dir = URL(fileURLWithPath: a[1])
func bytes(_ n: String) -> Data {
    guard let d = try? Data(contentsOf: dir.appendingPathComponent(n)) else { die("cannot read \(n)") }
    return d
}

final class Stop: NSObject, VZVirtualMachineDelegate {
    func guestDidStop(_ vm: VZVirtualMachine) { say("the guest shut down"); exit(0) }
    func virtualMachine(_ vm: VZVirtualMachine, didStopWithError e: Error) { die("stopped: \(e)") }
}

let p = VZMacPlatformConfiguration()
p.hardwareModel = VZMacHardwareModel(dataRepresentation: bytes("HardwareModel.bin"))!
p.machineIdentifier = VZMacMachineIdentifier(dataRepresentation: bytes("MachineIdentifier.bin"))!
p.auxiliaryStorage = VZMacAuxiliaryStorage(url: dir.appendingPathComponent("AuxiliaryStorage"))
let c = VZVirtualMachineConfiguration()
c.platform = p
c.bootLoader = VZMacOSBootLoader()
c.cpuCount = cpus
c.memorySize = mem << 30
let g = VZMacGraphicsDeviceConfiguration()
g.displays = [VZMacGraphicsDisplayConfiguration(widthInPixels: 1920, heightInPixels: 1200, pixelsPerInch: 80)]
c.graphicsDevices = [g]
c.keyboards = [VZMacKeyboardConfiguration()]
c.pointingDevices = [VZMacTrackpadConfiguration()]
c.entropyDevices = [VZVirtioEntropyDeviceConfiguration()]
let net = VZVirtioNetworkDeviceConfiguration()
net.attachment = VZNATNetworkDeviceAttachment()
let mac = String(decoding: bytes("MACAddress.txt"), as: UTF8.self).trimmingCharacters(in: .whitespacesAndNewlines)
net.macAddress = VZMACAddress(string: mac)!
c.networkDevices = [net]

let options = VZMacOSVirtualMachineStartOptions()
do {
    c.storageDevices = [VZVirtioBlockDeviceConfiguration(
        attachment: try VZDiskImageStorageDeviceAttachment(url: dir.appendingPathComponent("Disk.img"), readOnly: false))]
    try c.validate()
    if a.count == 7, a[5] == "--provision" {
        guard let password = readLine(strippingNewline: true), !password.isEmpty else { die("no password on stdin") }
        let o = VZMacGuestProvisioningOptions()
        o.fullName = "emu admin"
        o.username = a[6]
        o.password = password
        o.logsInAutomatically = false
        o.enablesRemoteLogin = true
        try options.setGuestProvisioning(o)
    }
} catch { die("\(error)") }

let vm = VZVirtualMachine(configuration: c)
let delegate = Stop()
vm.delegate = delegate
func force(_ why: String, _ code: Int32) {
    say("\(why); forcing the stop")
    vm.stop { e in
        if let e { say("stop: \(e)") }
        exit(code)
    }
}
signal(SIGTERM, SIG_IGN)
let term = DispatchSource.makeSignalSource(signal: SIGTERM, queue: .main)
term.setEventHandler { force("SIGTERM", 5) }
term.resume()
DispatchQueue.main.asyncAfter(deadline: .now() + limit) { force("time bound of \(Int(limit)) s", 3) }
vm.start(options: options) { e in
    if let e { die("start: \(e)") }
    say("started \(mac)")
}
dispatchMain()
