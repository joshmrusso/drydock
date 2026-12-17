package doctor

// Pinned bd release (spec C4.1). Change these only together with a re-run of the S1 contract test.
const (
	// BdVersion is the bd version Drydock is tested against.
	BdVersion = "1.4.0"
	// BdTarballSHA256 is the sha256 of the pinned release tarball beads_1.4.0_linux_amd64.tar.gz,
	// as recorded in spec C4.1. It identifies the release; doctor checks the extracted binary
	// against BdBinarySHA256.
	BdTarballSHA256 = "aa15ed0645ad56ccccfb152d636c88877a3b8715c5c0c4a517da72dab0b81c5d"
)

// BdBinarySHA256 maps GOOS/GOARCH to the sha256 of the bd binary extracted from the pinned 1.4.0
// release tarball for that platform. Doctor fails on platforms with no entry.
//
// linux/amd64: extracted from the tarball whose sha256 is BdTarballSHA256.
var BdBinarySHA256 = map[string]string{
	"linux/amd64": "f4c1bb234927f58cb591fe581f27187999fad378a7dca11f114cb27ded5c6d06",
}
