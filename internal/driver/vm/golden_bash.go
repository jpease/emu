package vm

import (
	"fmt"
	"path/filepath"

	"github.com/jpease/emu/internal/policy"
)

// kindSource is the manifest KIND of the GNU bash every golden builds from source; it is not a vm_tools kind.
const kindSource policy.VMToolKind = "source"

// pin is one downloaded file, pinned by its sha256.
type pin struct{ url, sha256 string }

// gnuBash is the GNU bash a golden carries unless vm_tools provides its own `bash`: the release tarball and the
// official patches, applied in order, so the build's patch level is len(patches). The host checks each file against
// its pin, and provision.sh tool-bash checks it again in the guest. Each file was checked once against its GNU .sig
// (Chet Ramey's key 7C0135FB088AAF6C66C650B9BB5869F064EA74AB from gnu-keyring.gpg) when it was pinned; provisioning
// does not check signatures. A new patch: append it with its sha256 (TestGNUBashPins checks the list).
var gnuBash = struct {
	base    string
	tarball pin
	patches []pin
}{
	base:    "5.3",
	tarball: pin{"https://ftp.gnu.org/gnu/bash/bash-5.3.tar.gz", "0d5cd86965f869a26cf64f4b71be7b96f90a3ba8b3d74e27e8e9d9d5550f31ba"},
	patches: []pin{
		{"https://ftp.gnu.org/gnu/bash/bash-5.3-patches/bash53-001", "1f608434364af86b9b45c8b0ea3fb3b165fb830d27697e6cdfc7ac17dee3287f"},
		{"https://ftp.gnu.org/gnu/bash/bash-5.3-patches/bash53-002", "e385548a00130765ec7938a56fbdca52447ab41fabc95a25f19ade527e282001"},
		{"https://ftp.gnu.org/gnu/bash/bash-5.3-patches/bash53-003", "f245d9c7dc3f5a20d84b53d249334747940936f09dc97e1dcb89fc3ab37d60ed"},
		{"https://ftp.gnu.org/gnu/bash/bash-5.3-patches/bash53-004", "9591d245045529f32f0812f94180b9d9ce9023f5a765c039b852e5dfc99747d0"},
		{"https://ftp.gnu.org/gnu/bash/bash-5.3-patches/bash53-005", "cca1ef52dbbf433bc98e33269b64b2c814028efe2538be1e2c9a377da90bc99d"},
		{"https://ftp.gnu.org/gnu/bash/bash-5.3-patches/bash53-006", "29119addefed8eff91ae37fd51822c31780ee30d4a28376e96002706c995ff10"},
		{"https://ftp.gnu.org/gnu/bash/bash-5.3-patches/bash53-007", "c0976bbfffa1453c7cfdd62058f206a318568ff2d690f5d4fa048793fa3eb299"},
		{"https://ftp.gnu.org/gnu/bash/bash-5.3-patches/bash53-008", "097cd723cbfb8907674ac32214063a3fd85282657ec5b4e544d2c0f719653fb4"},
		{"https://ftp.gnu.org/gnu/bash/bash-5.3-patches/bash53-009", "eee30fe78a4b0cb2fe20e010e00308899cfc613e0774ebb3c8557a1552f24f8c"},
		{"https://ftp.gnu.org/gnu/bash/bash-5.3-patches/bash53-010", "cf76f1cce2ea300c18bff9f002d21f280cc931acd17c28518110b93fe6e72569"},
		{"https://ftp.gnu.org/gnu/bash/bash-5.3-patches/bash53-011", "0298df8f5ea2a31d3be43ed7d269c5b3c7c342dd5b570bea7f64d66dcbbe7531"},
		{"https://ftp.gnu.org/gnu/bash/bash-5.3-patches/bash53-012", "d71379b39bebaedaf123414414e77fb458a0a43b9ad3116594c6df7ca6754573"},
		{"https://ftp.gnu.org/gnu/bash/bash-5.3-patches/bash53-013", "042f9cda967e24bf4211944697441e93d06ff42b4b998629a98a1b249279f200"},
		{"https://ftp.gnu.org/gnu/bash/bash-5.3-patches/bash53-014", "bd4360b401d38507e358783dcad8536a99c6789f0d3a5bd0cfb8c4a34144696c"},
		{"https://ftp.gnu.org/gnu/bash/bash-5.3-patches/bash53-015", "55b79ceee2fc27f6767eed697e939a7eb2fe2a28c01556bd75f18d581014f46e"},
		{"https://ftp.gnu.org/gnu/bash/bash-5.3-patches/bash53-016", "9ea29b266b7d24cb34d0ff3f1c4631e4d527bfe2d1ef15d17cdb924bf31ef767"},
		{"https://ftp.gnu.org/gnu/bash/bash-5.3-patches/bash53-017", "443b927b45c1558ca72052410f8b8f6e5152b617ed707061a2781d4375b0d1c3"},
		{"https://ftp.gnu.org/gnu/bash/bash-5.3-patches/bash53-018", "ae715d76c50341d7d7095e9a8d2eeed1ca9546152c2ac7289206f90cf30ac697"},
		{"https://ftp.gnu.org/gnu/bash/bash-5.3-patches/bash53-019", "a25c581e4d0057dea3833918438a930e2e86ee4c6dc17fe15267b7f04cbc4e3d"},
		{"https://ftp.gnu.org/gnu/bash/bash-5.3-patches/bash53-020", "df217ed3a9122aa2286d9b67bbe348661b6a9db262b580c29150dae55d532896"},
	},
}

// bashTool is gnuBash as an entry of the tool set: version BASE.PATCHLEVEL, as `bash --version` prints it, with the
// tarball's digest in the manifest.
func bashTool() policy.VMTool {
	return policy.VMTool{Name: "bash", Version: fmt.Sprintf("%s.%d", gnuBash.base, len(gnuBash.patches)), Kind: kindSource,
		URL: gnuBash.tarball.url, SHA256: gnuBash.tarball.sha256, Bin: []string{"bin/bash"}, Check: []string{"--version"}}
}

// sourcePins are the files a source build fetches, the tarball first, then the patches in order; none for other
// kinds.
func sourcePins(t policy.VMTool) []pin {
	if t.Kind != kindSource {
		return nil
	}
	return append([]pin{gnuBash.tarball}, gnuBash.patches...)
}

// sourceStream is the host tar that streams a source build's files, named by their digests, into tool-bash.
func sourceStream(files []string) []string {
	args := []string{"--no-mac-metadata", "-C", filepath.Dir(files[0]), "-cf", "-"}
	for _, f := range files {
		args = append(args, filepath.Base(f))
	}
	return args
}
