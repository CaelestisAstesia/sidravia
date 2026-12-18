package driver

import (
	"crypto/md5"
	"encoding/binary"
	"fmt"

	"sidravia/internal/connection/auth/internal/drcom/settings"
	protocol "sidravia/internal/connection/auth/protocol"
)

// Fixed packet lengths used by the DrCOM520D wire codec.
const (
	challengeRequestLength = 20

	ka1RequestLength    = 42
	ka2RequestLength    = 40
	logoutRequestLength = 80

	usernameFieldLength = 36
	hostNameFieldLength = 32
	hostOSFieldLength   = 32
	macLength           = 6
	authInfoLength      = 16

	// Login module regions owned by the experimental layout. The module
	// version record replaces the ordinary host_os field unless an explicit OS
	// override is present; the module file hash follows the OS suffix.
	loginModuleVersionOffset  = 182
	loginModuleVersionLength  = 10
	loginModuleFileHashOffset = 246
	loginModuleFileHashLength = 40

	challengePaddingLength    = 15
	maxResponseDatagramLength = 4096
)

// KA2 type values.
const (
	ka2Type1 byte = 1
	ka2Type3 byte = 3
)

// ka2InitVersionHi and ka2InitVersionLo are the two version bytes carried by
// the first Type1 KA2 packet. Every later KA2 carries the institution
// keep-alive version. They are immutable constants, not package-level mutable
// state.
const (
	ka2InitVersionHi byte = 0x0f
	ka2InitVersionLo byte = 0x27
)

// loginInput is the immutable, caller-supplied input for building Login and
// Logout requests. All fields are value types or strings, so a loginInput
// value can be passed by copy without sharing mutable state. Salt and Auth
// Info are not part of this value: they are owned by the Run and supplied to
// each builder separately.
type loginInput struct {
	username   string
	password   string
	mac        [6]byte
	clientIPv4 [4]byte
	hostName   string
	hostOS     string
	// useHostOSOverride replaces the module version record at [182,192) with
	// the encoded host OS text from an explicit context override.
	useHostOSOverride bool
	// moduleVersion and moduleFileHash are the selected module's wire identity
	// copied from the Institution Profile.
	moduleVersion      [10]byte
	moduleFileHash     [40]byte
	primaryDNS         [4]byte
	secondaryDNS       [4]byte
	dhcpServerIPv4     [4]byte
	osInfo             [20]byte
	controlCheckStatus byte
	adapterNum         byte
	ipdog              byte
	authVersion        [2]byte

	// loginIPDogPadding, loginDHCPPadding and loginAuthExtensionPadding are the
	// three fixed-width Login padding regions carried from the institution
	// Profile. They are written only at [106,110), [154,162) and [326,328).
	loginIPDogPadding [4]byte
	loginDHCPPadding  [8]byte
}

// encodeUsername owns the shared save, Login and Logout wire representation.
func encodeUsername(value string) ([]byte, error) {
	encoded, err := settings.EncodeText(value)
	if err != nil {
		return nil, fmt.Errorf("username cannot be encoded as protocol text: %w", err)
	}
	if len(encoded) > usernameFieldLength {
		return nil, fmt.Errorf("encoded username is %d bytes, exceeds %d", len(encoded), usernameFieldLength)
	}
	return encoded, nil
}

// encodeCredentialFields encodes the username, password, host name and host OS
// as protocol text and enforces the documented field bounds. It returns the
// encoded slices in packet order. Errors carry field names and lengths but
// never the input text.
func encodeCredentialFields(in loginInput) (username, password, hostName, hostOS []byte, err error) {
	if username, err = encodeUsername(in.username); err != nil {
		return nil, nil, nil, nil, err
	}
	if password, err = settings.EncodeText(in.password); err != nil {
		return nil, nil, nil, nil, fmt.Errorf("password cannot be encoded as protocol text: %w", err)
	}
	if hostName, err = settings.EncodeText(in.hostName); err != nil {
		return nil, nil, nil, nil, fmt.Errorf("host name cannot be encoded as protocol text: %w", err)
	}
	if len(hostName) > hostNameFieldLength {
		return nil, nil, nil, nil, fmt.Errorf("encoded host name is %d bytes, exceeds %d", len(hostName), hostNameFieldLength)
	}
	if hostOS, err = settings.EncodeText(in.hostOS); err != nil {
		return nil, nil, nil, nil, fmt.Errorf("host os cannot be encoded as protocol text: %w", err)
	}
	if len(hostOS) > hostOSFieldLength {
		return nil, nil, nil, nil, fmt.Errorf("encoded host os is %d bytes, exceeds %d", len(hostOS), hostOSFieldLength)
	}
	return username, password, hostName, hostOS, nil
}

// encodeLogoutCredentialFields encodes only the username and password needed
// by the Logout request. Host name and host OS are not part of Logout, so an
// unusable host field must not prevent best-effort cleanup.
func encodeLogoutCredentialFields(in loginInput) (username, password []byte, err error) {
	if username, err = encodeUsername(in.username); err != nil {
		return nil, nil, err
	}
	if password, err = settings.EncodeText(in.password); err != nil {
		return nil, nil, fmt.Errorf("password cannot be encoded as protocol text: %w", err)
	}
	return username, password, nil
}

const (
	officialChallengeSequenceOffset = 1
	officialChallengeTimeOffset     = 2
	officialChallengeMarkerOffset   = 4
	officialChallengeMarker         = 0x32
)

// buildOfficialChallengeRequest builds the observed official-client shape:
// 01 <sequence> <LE16 time> 32 <15-byte padding>.
func buildOfficialChallengeRequest(seed uint16, padding [15]byte, now uint32) []byte {
	out := make([]byte, challengeRequestLength)
	out[0] = 0x01
	out[officialChallengeSequenceOffset] = byte(seed)
	binary.LittleEndian.PutUint16(out[officialChallengeTimeOffset:officialChallengeTimeOffset+2], uint16(now))
	out[officialChallengeMarkerOffset] = officialChallengeMarker
	copy(out[5:20], padding[:])
	return out
}

// officialChallengeResponseMatches checks only the echoed sequence and the
// two time bytes. Bytes [4:8) are the salt, not a time continuation.
func officialChallengeResponseMatches(request, response []byte) bool {
	return len(request) >= 4 && len(response) >= 44 && response[0] == 0x02 &&
		response[1] == request[1] && response[2] == request[2] && response[3] == request[3]
}

// challengeResponse carries the salt extracted from a Challenge response.
type challengeResponse struct {
	salt [4]byte
}

// parseChallengeResponse validates the 8-byte structural minimum and extracts salt.
func parseChallengeResponse(resp []byte) (challengeResponse, error) {
	if err := validateResponseLength("challenge response", resp, 8); err != nil {
		return challengeResponse{}, err
	}
	if resp[0] != 0x02 {
		return challengeResponse{}, invalidResponse(protocol.ExchangeInvalidOpcode, "challenge response opcode 0x%02x, expected 0x02", resp[0])
	}
	var salt [4]byte
	copy(salt[:], resp[4:8])
	return challengeResponse{salt: salt}, nil
}

// buildLoginRequest appends the password extension, aligns the MAC region and computes both checksums.
func buildLoginRequest(in loginInput, salt [4]byte) ([]byte, error) {
	username, password, hostName, hostOS, err := encodeCredentialFields(in)
	if err != nil {
		return nil, err
	}

	if len(password) > 32 {
		return nil, fmt.Errorf("experimental password exceeds 32 encoded bytes")
	}
	digestA := md5A(salt[:], password)
	macXORed, err := macXOR(in.mac, digestA)
	if err != nil {
		return nil, fmt.Errorf("compute mac xor: %w", err)
	}
	digestB := md5B(salt[:], password)
	digestC := md5C(in.clientIPv4)

	marker := 314 + len(password)
	aligned := (marker + 14 + 3) &^ 3
	out := make([]byte, aligned+2)
	writeLoginHeader(out, len(username))
	writeLoginCredentialRegion(out, digestA, username, in.controlCheckStatus, in.adapterNum, macXORed, digestB)
	writeLoginIPRegion(out, in.clientIPv4, digestC, in.ipdog, in.loginIPDogPadding)

	copy(out[97:101], []byte{0x14, 0, 7, 0x0b})
	digest := md5.Sum(out[:101])
	copy(out[97:105], digest[:8])

	writeLoginHostRegion(out, hostName, in.primaryDNS, in.dhcpServerIPv4, in.secondaryDNS, in.osInfo, in.loginDHCPPadding)
	writeLoginModuleRegion(out, in, hostOS)
	copy(out[310:312], in.authVersion[:])
	out[313] = byte(len(password))
	copy(out[314:marker], officialPasswordExtension(password, digestA))
	copy(out[marker:], []byte{2, 12, 1, 0x26, 7, 0x11})
	copy(out[marker+8:marker+14], in.mac[:])
	copy(out[marker+2:], crc1968(out[:aligned]))
	binary.LittleEndian.PutUint16(out[aligned:], uint16(moduleChecksum(out[:aligned])))
	return out, nil
}

// officialPasswordExtension projects the password through MD5-A. It is the
// observed official 350 extension payload (without the two-byte length).
func officialPasswordExtension(password, digestA []byte) []byte {
	out := make([]byte, len(password))
	for i, value := range password {
		rotated := digestA[i%authInfoLength] ^ value
		out[i] = (rotated >> 5) | (rotated << 3)
	}
	return out
}

// writeLoginHeader writes the fixed [0,4) header and the length byte at offset
// 3, which is 20 plus the encoded username length.
func writeLoginHeader(out []byte, usernameLen int) {
	out[0] = 0x03
	out[1] = 0x01
	out[2] = 0x00
	out[3] = byte(20 + usernameLen)
}

// writeLoginCredentialRegion writes MD5-A at [4,20), the username at
// [20,20+len), control_check_status at 56, adapter_num at 57, the MAC XOR at
// [58,64) and MD5-B at [64,80).
func writeLoginCredentialRegion(out, digestA, username []byte, controlCheckStatus, adapterNum byte, macXORed, digestB []byte) {
	copy(out[4:20], digestA)
	copy(out[20:20+len(username)], username)
	out[56] = controlCheckStatus
	out[57] = adapterNum
	copy(out[58:64], macXORed)
	copy(out[64:80], digestB)
}

// writeLoginIPRegion writes the IP section marker and reported IPv4 at
// [80,85), MD5-C at [97,105), IPDog at 105 and the 4-byte IPDog padding at
// [106,110).
func writeLoginIPRegion(out []byte, clientIPv4 [4]byte, digestC []byte, ipdog byte, ipDogPadding [4]byte) {
	out[80] = 0x01
	copy(out[81:85], clientIPv4[:])
	copy(out[97:105], digestC)
	out[105] = ipdog
	copy(out[106:110], ipDogPadding[:])
}

// writeLoginHostRegion writes host_name at [110,110+len), the primary DNS at
// [142,146), DHCP IPv4 at [146,150), secondary DNS at [150,154), the 8-byte
// DHCP padding at [154,162) and os_info at [162,182).
func writeLoginHostRegion(out, hostName []byte, primaryDNS, dhcpServerIPv4, secondaryDNS [4]byte, osInfo [20]byte, dhcpPadding [8]byte) {
	copy(out[110:110+len(hostName)], hostName)
	copy(out[142:146], primaryDNS[:])
	copy(out[146:150], dhcpServerIPv4[:])
	copy(out[150:154], secondaryDNS[:])
	copy(out[154:162], dhcpPadding[:])
	copy(out[162:182], osInfo[:])
}

// writeLoginModuleRegion writes the selected module version record at
// [182,192) unless an explicit OS override replaces that field, then writes the
// selected module file hash as ASCII at [246,286).
func writeLoginModuleRegion(out []byte, in loginInput, hostOS []byte) {
	if in.useHostOSOverride {
		copy(out[182:182+len(hostOS)], hostOS)
	} else {
		copy(out[loginModuleVersionOffset:loginModuleVersionOffset+loginModuleVersionLength], in.moduleVersion[:])
	}
	copy(out[loginModuleFileHashOffset:loginModuleFileHashOffset+loginModuleFileHashLength], in.moduleFileHash[:])
}

// loginResponseKind tags a parsed Login response as success or rejection.
type loginResponseKind uint8

const (
	loginResponseSuccess   loginResponseKind = 1
	loginResponseRejection loginResponseKind = 2
)

// loginResponse is the tagged result of parsing a Login response. On success
// it carries the 16-byte Auth Info; on rejection it carries the one-byte wire
// error code. It never retains username or password.
type loginResponse struct {
	kind     loginResponseKind
	authInfo [16]byte
	code     byte
}

// parseLoginResponse parses a structurally bounded Login response: opcode 0x04
// requires at least 39 bytes and yields Auth Info, while opcode 0x05 requires
// at least 5 bytes and yields the wire rejection code.
func parseLoginResponse(resp []byte) (loginResponse, error) {
	if err := validateResponseLength("login response", resp, 1); err != nil {
		return loginResponse{}, err
	}
	switch resp[0] {
	case 0x04:
		if err := validateResponseLength("login success response", resp, 39); err != nil {
			return loginResponse{}, err
		}
		var authInfo [16]byte
		copy(authInfo[:], resp[23:39])
		return loginResponse{kind: loginResponseSuccess, authInfo: authInfo}, nil
	case 0x05:
		if err := validateResponseLength("login rejection response", resp, 5); err != nil {
			return loginResponse{}, err
		}
		return loginResponse{kind: loginResponseRejection, code: resp[4]}, nil
	default:
		return loginResponse{}, invalidResponse(protocol.ExchangeInvalidOpcode, "login response opcode 0x%02x, expected 0x04 or 0x05", resp[0])
	}
}

// buildKA1Request builds the documented 42-byte KA1 request. digestA is the
// 16-byte MD5-A computed with the current salt; authInfo is the value refilled
// by the Login success response; timestamp is the BE u16 supplied by the Run.
func buildKA1Request(digestA []byte, authInfo [16]byte, timestamp uint16) ([]byte, error) {
	if len(digestA) != authInfoLength {
		return nil, fmt.Errorf("md5-a digest is %d bytes, expected %d", len(digestA), authInfoLength)
	}
	out := make([]byte, ka1RequestLength)
	out[0] = 0xff
	copy(out[1:17], digestA)
	copy(out[20:36], authInfo[:])
	binary.BigEndian.PutUint16(out[36:38], timestamp)
	// [17,20), [38,42) zero.
	return out, nil
}

// buildOfficialPingRequest builds the observed official-client 38-byte KA1
// request.
func buildOfficialPingRequest(digestA []byte, authInfo [16]byte, timestamp uint16) ([]byte, error) {
	ping, err := buildKA1Request(digestA, authInfo, timestamp)
	if err != nil {
		return nil, err
	}
	ping = ping[:38]
	binary.LittleEndian.PutUint16(ping[36:38], timestamp)
	return ping, nil
}

// isCompleteKA1Response reports whether datagram is a structurally complete,
// bounded KA1 response by opcode. It is used by the stale receive loop to
// recognize a late KA1 response without advancing state.
func isCompleteKA1Response(datagram []byte) bool {
	return len(datagram) >= 1 && len(datagram) <= maxResponseDatagramLength && datagram[0] == 0x07
}

// buildLogoutRequest builds the exact 80-byte Logout request. It validates and
// encodes only the username and password, so an unusable host field cannot
// prevent best-effort cleanup. It uses the fresh salt supplied by the Run for
// MD5-A and MAC XOR, and the Auth Info refilled by the Login success response.
func buildLogoutRequest(in loginInput, salt [4]byte, authInfo [16]byte) ([]byte, error) {
	username, password, err := encodeLogoutCredentialFields(in)
	if err != nil {
		return nil, err
	}

	input := append([]byte{6, 1}, salt[:]...)
	input = append(input, password...)
	digest := md5.Sum(input)
	digestA := digest[:]

	macXORed, err := macXOR(in.mac, digestA)
	if err != nil {
		return nil, fmt.Errorf("compute mac xor: %w", err)
	}

	out := make([]byte, logoutRequestLength)
	out[0] = 0x06
	out[1] = 0x01
	out[2] = 0x00
	out[3] = byte(20 + len(username))
	copy(out[4:20], digestA)
	copy(out[20:20+len(username)], username)
	out[56] = in.controlCheckStatus
	out[57] = in.adapterNum
	copy(out[58:64], macXORed)
	copy(out[64:80], authInfo[:])
	return out, nil
}

// parseLogoutACK validates the one-byte structural minimum and opcode.
func parseLogoutACK(resp []byte) error {
	if err := validateResponseLength("logout response", resp, 1); err != nil {
		return err
	}
	if resp[0] != 0x04 {
		return invalidResponse(protocol.ExchangeInvalidOpcode, "logout response opcode 0x%02x, expected 0x04", resp[0])
	}
	return nil
}

func validateResponseLength(label string, resp []byte, minimum int) error {
	if len(resp) < minimum {
		return invalidResponse(protocol.ExchangeInvalidLength, "%s is %d bytes, need at least %d", label, len(resp), minimum)
	}
	if len(resp) > maxResponseDatagramLength {
		return invalidResponse(protocol.ExchangeInvalidLength, "%s is %d bytes, maximum is %d", label, len(resp), maxResponseDatagramLength)
	}
	return nil
}
