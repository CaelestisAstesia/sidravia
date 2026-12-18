package driver

import (
	"bytes"
	"encoding/binary"
	"strings"
	"testing"

	"sidravia/internal/connection/auth/internal/drcom/settings"
)

// TestOfficial350LoginLayout proves the observed official-client layout:
// a 350-byte login, the 21-byte password extension ending at 333, the real
// checksum input and the aligned trailing checksum. It uses synthetic values.
func TestOfficial350LoginLayout(t *testing.T) {
	in := fictionalExperimentalInput()
	in.authVersion = [2]byte{0x32, 0x00}
	in.password = "local-test-password" // 19 encoded bytes, synthetic
	in.moduleVersion = [10]byte{68, 114, 67, 79, 77, 0, 207, 7, 50, 0}
	copy(in.moduleFileHash[:], "83b00a30ad55ba9edd8ed37570eddf82333bdb88")

	salt := [4]byte{0xde, 0x01, 0x44, 0xca}

	got, err := buildLoginRequest(in, salt)
	if err != nil {
		t.Fatalf("buildLoginRequest: %v", err)
	}
	if !bytes.Equal(got[182:192], []byte{68, 114, 67, 79, 77, 0, 207, 7, 50, 0}) {
		t.Fatal("login client signature mismatch")
	}
	if string(got[246:286]) != "83b00a30ad55ba9edd8ed37570eddf82333bdb88" {
		t.Fatalf("login module file hash = %q", got[246:286])
	}
	if len(got) != 350 {
		t.Fatalf("login length = %d, want %d", len(got), 350)
	}
	if !bytes.Equal(got[310:312], []byte{0x32, 0x00}) {
		t.Fatalf("auth version = %x", got[310:312])
	}
	if !bytes.Equal(got[333:335], []byte{0x02, 0x0c}) {
		t.Fatalf("extension marker = %x", got[333:335])
	}
	if got[312] != 0 || got[313] != 19 {
		t.Fatalf("extension length = %x", got[312:314])
	}
	if !bytes.Equal(got[314:333], []byte{
		0xa1, 0xa6, 0x83, 0xec, 0x20, 0xd6, 0x9a, 0xe7, 0x7f, 0x17,
		0x36, 0x34, 0x99, 0x7f, 0x8e, 0x7b, 0xb9, 0x4e, 0xbb,
	}) {
		t.Fatalf("extension = %x, want official8 vector", got[314:333])
	}
	if got[339] != 0 || got[340] != 0 || got[347] != 0 {
		t.Fatalf("fixed zero fields = %x %x %x", got[339], got[340], got[347])
	}
	if !bytes.Equal(got[341:347], in.mac[:]) {
		t.Fatalf("raw MAC = %x", got[341:347])
	}
	if binary.LittleEndian.Uint16(got[348:]) != uint16(moduleChecksum(got[:348])) {
		t.Fatalf("tail = %x", got[348:350])
	}
	checksumInput := make([]byte, 348)
	copy(checksumInput, got[:348])
	copy(checksumInput[335:339], []byte{0x01, 0x26, 0x07, 0x11})
	if want := crc1968(checksumInput); !bytes.Equal(got[335:339], want) {
		t.Fatalf("checksum = %x, want %x", got[335:339], want)
	}
}

// TestProfileModuleIdentityReachesLogin proves the experimental Profile supplies
// the module version record and module file hash written by Login.
func TestProfileModuleIdentityReachesLogin(t *testing.T) {
	run, err := NewFactory().CreateAuthenticationProtocolRun(factoryInputs(validConfig(t), testCredential(), testBinding(t)))
	if err != nil {
		t.Fatalf("create run: %v", err)
	}
	in := run.(*drcom520dRun).definition.login
	packet, err := buildLoginRequest(in, [4]byte{})
	if err != nil {
		t.Fatalf("buildLoginRequest: %v", err)
	}
	if !bytes.Equal(packet[182:192], []byte{0x00, 0x11, 0x22, 0x33, 0x44, 0x55, 0x66, 0x77, 0x88, 0x99}) {
		t.Fatalf("module version = %x", packet[182:192])
	}
	if string(packet[246:286]) != "0123456789abcdef0123456789abcdef01234567" {
		t.Fatalf("module file hash = %q", packet[246:286])
	}
}

func TestOfficialChallengeShape(t *testing.T) {
	got := buildOfficialChallengeRequest(5, [15]byte{}, 0xdd97)
	if len(got) != challengeRequestLength {
		t.Fatalf("challenge length = %d", len(got))
	}
	want := append([]byte{0x01, 0x05, 0x97, 0xdd, 0x32, 0x00}, make([]byte, 14)...)
	if !bytes.Equal(got, want) {
		t.Fatalf("challenge = %x, want %x", got, want)
	}

	response := append([]byte{0x02, 0x05, 0x97, 0xdd, 0xde, 0x01, 0x44, 0xca}, make([]byte, 36)...)
	if !officialChallengeResponseMatches(got, response) {
		t.Fatal("official challenge response was rejected")
	}
	response[4] = 0x00 // salt byte must not participate in correlation
	if !officialChallengeResponseMatches(got, response) {
		t.Fatal("salt byte incorrectly participates in challenge correlation")
	}
	response[2] = 0x00
	if officialChallengeResponseMatches(got, response) {
		t.Fatal("wrong time byte was accepted")
	}
}

func TestOfficialKA1ShapeAndReply(t *testing.T) {
	digestA := bytes.Repeat([]byte{0x11}, 16)
	authInfo := [16]byte{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16}
	ping, err := buildOfficialPingRequest(digestA, authInfo, 0xdd98)
	if err != nil {
		t.Fatalf("buildOfficialPingRequest: %v", err)
	}
	if len(ping) != 38 || ping[0] != 0xff {
		t.Fatalf("official KA1 shape = %d/%02x", len(ping), ping[0])
	}
	if !bytes.Equal(ping[1:17], digestA) || !bytes.Equal(ping[20:36], authInfo[:]) {
		t.Fatalf("official KA1 fields do not match")
	}
	if !bytes.Equal(ping[36:38], []byte{0x98, 0xdd}) {
		t.Fatalf("official KA1 timestamp = %x", ping[36:38])
	}

	exec := &execution{definition: runDefinition{cfg: settings.Institution{
		AuthVersion: [2]byte{0x32, 0},
	}}}
	if !exec.acceptsPingReply(append([]byte{0x07, 0x00}, make([]byte, 18)...)) {
		t.Fatal("official 20-byte KA1 reply rejected")
	}
	framed := make([]byte, 72)
	framed[0], framed[2], framed[4] = 7, 16, 6
	if !exec.acceptsPingReply(framed) {
		t.Fatal("framed campus KA1 reply rejected")
	}
	if exec.acceptsPingReply(bytes.Repeat([]byte{0x07}, 72)) {
		t.Fatal("accepted malformed 72-byte reply")
	}
}

func TestOfficialPasswordExtensionVector(t *testing.T) {
	digestA := []byte{0x58, 0xbb, 0x13, 0xfc, 0x68, 0xf7, 0x27, 0x99,
		0x9c, 0x96, 0xeb, 0xf6, 0x52, 0x9c, 0xa2, 0x18}
	want := []byte{0xa1, 0xa6, 0x83, 0xec, 0x20, 0xd6, 0x9a, 0xe7, 0x7f, 0x17,
		0x36, 0x34, 0x99, 0x7f, 0x8e, 0x7b, 0xb9, 0x4e, 0xbb}
	if got := officialPasswordExtension([]byte("local-test-password"), digestA); !bytes.Equal(got, want) {
		t.Fatalf("extension = %x, want %x", got, want)
	}
}

func TestOfficialType3Checksum(t *testing.T) {
	packet := []byte{
		0x07, 0x01, 0x28, 0x00, 0x0b, 0x03, 0x0f, 0x27,
		0x8e, 0x66, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00,
		0x11, 0x22, 0x33, 0x44, 0x55, 0x66, 0x77, 0x88,
		0x00, 0x00, 0x00, 0x00, 0xc0, 0xa8, 0x4c, 0x14,
		0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00,
	}
	if got := moduleChecksum(packet); got != 0x014af2df {
		t.Fatalf("official Type3 checksum = %08x, want 014af2df", got)
	}
}

func TestOfficialVariablePasswordLayout(t *testing.T) {
	for _, size := range []int{1, 16, 19, 20, 32} {
		in := fictionalExperimentalInput()
		in.authVersion = [2]byte{0x32, 0}
		in.password = strings.Repeat("x", size)
		packet, err := buildLoginRequest(in, [4]byte{})
		if err != nil {
			t.Fatal(err)
		}
		marker := 314 + size
		if len(packet) != ((marker+17)&^3)+2 || !bytes.Equal(packet[marker:marker+2], []byte{2, 12}) || !bytes.Equal(packet[marker+8:marker+14], in.mac[:]) {
			t.Fatalf("incorrect layout for %d bytes", size)
		}
	}
}

func TestConfiguredAuthVersionChangesFieldAndChecksums(t *testing.T) {
	input := fictionalExperimentalInput()
	input.password = "local-test-password"
	for _, version := range [][2]byte{{0x32, 0}, {0x2c, 0}, {0xab, 0x12}} {
		input.authVersion = version
		packet, err := buildLoginRequest(input, [4]byte{1, 2, 3, 4})
		if err != nil {
			t.Fatal(err)
		}
		if len(packet) != 350 || !bytes.Equal(packet[310:312], version[:]) || packet[313] != 19 {
			t.Fatal("configured field changed layout")
		}
		if binary.LittleEndian.Uint16(packet[348:]) != uint16(moduleChecksum(packet[:348])) {
			t.Fatal("tail missing configured field")
		}
		crcInput := append([]byte(nil), packet[:348]...)
		copy(crcInput[335:339], []byte{1, 0x26, 7, 0x11})
		if !bytes.Equal(packet[335:339], crc1968(crcInput)) {
			t.Fatal("CRC missing configured field")
		}
	}
}
