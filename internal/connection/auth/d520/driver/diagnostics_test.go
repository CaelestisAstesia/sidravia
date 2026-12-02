package driver

import (
	"context"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"os"
	"reflect"
	"syscall"
	"testing"
	"time"

	"sidravia/internal/connection/auth/d520/internal/settings"
	"sidravia/internal/connection/auth/protocol"
)

// TestDiagnosticPhaseConstantsAreStable proves the stable phase identifiers
// and boundary markers recorded by the diagnostic sink match the operator
// contract exactly.
func TestDiagnosticPhaseConstantsAreStable(t *testing.T) {
	want := []struct {
		name  string
		value string
	}{
		{phaseChallenge, "challenge"},
		{phaseLogin, "login"},
		{phaseBootstrapKA1, "bootstrap_ka1"},
		{phaseBootstrapKA2, "bootstrap_ka2"},
		{phaseKeepaliveKA1, "keepalive_ka1"},
		{phaseKeepaliveKA2, "keepalive_ka2"},
		{phaseLogout, "logout"},
	}
	for _, c := range want {
		if c.name != c.value {
			t.Errorf("phase constant %q != %q", c.name, c.value)
		}
	}
	if phaseBoundaryBegin != "begin" {
		t.Errorf("phaseBoundaryBegin = %q, want begin", phaseBoundaryBegin)
	}
	if phaseBoundaryEnd != "end" {
		t.Errorf("phaseBoundaryEnd = %q, want end", phaseBoundaryEnd)
	}
}

// captureDiagnostics records every diagnostic event in order for assertion. It
// never alters protocol behavior.
type captureDiagnostics struct {
	phases          []string
	datagrams       []captureDatagram
	outcomes        []captureOutcome
	networkFailures []captureNetworkFailure
	decisions       []capturedDecision
}

type captureOutcome struct {
	phase   string
	outcome protocol.AuthenticationProtocolExchangeOutcome
	length  int
}

func (d *captureDiagnostics) ExchangeOutcome(phase string, outcome protocol.AuthenticationProtocolExchangeOutcome, length int) {
	d.outcomes = append(d.outcomes, captureOutcome{phase, outcome, length})
}

func TestSafeResponseCategoriesPreserveParserAndClassifierFailures(t *testing.T) {
	wrongSequence := peerKA2Response(7, ka2Type1, [4]byte{})
	wrongType := peerKA2Response(0, ka2Type3, [4]byte{})
	cases := []struct {
		name  string
		parse func() error
		want  protocol.AuthenticationProtocolExchangeOutcome
	}{
		{"length", func() error { _, err := parseChallengeResponse([]byte{2}); return err }, protocol.ExchangeInvalidLength},
		{"opcode", func() error { _, err := parseChallengeResponse(make([]byte, 8)); return err }, protocol.ExchangeInvalidOpcode},
		{"sequence", func() error { _, err := parseKA2Response(wrongSequence, 0, ka2Type1, false); return err }, protocol.ExchangeInvalidSequence},
		{"type", func() error { _, err := parseKA2Response(wrongType, 0, ka2Type1, false); return err }, protocol.ExchangeInvalidType},
		{"classifier", func() error {
			e := newExecution(runDefinition{}, nil, protocol.NoopAuthenticationProtocolDiagnostics{})
			_, err := e.classifyKA2Response(0, ka2Type1, false)(wrongType)
			return err
		}, protocol.ExchangeInvalidType},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			err := c.parse()
			if err == nil || responseOutcome(err) != c.want {
				t.Fatalf("classification=%s err=%v", responseOutcome(err), err)
			}
		})
	}
}

func TestExchangeOutcomesDistinguishStaleInvalidAndTimeout(t *testing.T) {
	for _, kind := range []string{"stale", "invalid", "timeout"} {
		t.Run(kind, func(t *testing.T) {
			peer := newTestPeer(t, func([]byte) [][]byte {
				switch kind {
				case "stale":
					return [][]byte{{9}, peerChallengeResponse([4]byte{})}
				case "invalid":
					return [][]byte{{2}}
				}
				return nil
			})
			ex, err := openUDPExchange(t.Context(), "", [4]byte{127, 0, 0, 1}, settings.LocalPort{Mode: settings.LocalPortSystemAssigned}, netip.MustParseAddr("127.0.0.1"), uint16(peer.addr.Port))
			if err != nil {
				t.Fatal(err)
			}
			defer ex.close()
			sink := &captureDiagnostics{}
			classify := func(b []byte) (exchangeResponse, error) {
				if len(b) == 1 && b[0] == 9 {
					return responseIgnore, nil
				}
				_, err := parseChallengeResponse(b)
				if err != nil {
					return 0, err
				}
				return responseAccept, nil
			}
			_, failure := ex.roundTrip(context.Background(), 50*time.Millisecond, []byte{1}, classify, phaseChallenge, sink)
			want := protocol.ExchangeAccepted
			switch kind {
			case "invalid":
				want = protocol.ExchangeInvalidLength
			case "timeout":
				want = protocol.ExchangeNetworkTimeout
			}
			if len(sink.outcomes) == 0 {
				t.Fatal("missing outcome")
			}
			last := sink.outcomes[len(sink.outcomes)-1]
			if last.phase != phaseChallenge || last.outcome != want {
				t.Fatalf("outcomes=%v", sink.outcomes)
			}
			if kind == "stale" {
				if failure != nil || len(sink.outcomes) != 2 || sink.outcomes[0].outcome != protocol.ExchangeStaleIgnored {
					t.Fatalf("stale outcomes=%v failure=%v", sink.outcomes, failure)
				}
			} else if failure == nil {
				t.Fatal("failed exchange accepted")
			}
		})
	}
}

type captureDatagram struct {
	phase     string
	direction protocol.AuthenticationProtocolDatagramDirection
	hex       string
}

func (d *captureDiagnostics) PhaseEvent(phase, boundary string) {
	d.phases = append(d.phases, phase+":"+boundary)
}

func (d *captureDiagnostics) DatagramEvent(phase string, direction protocol.AuthenticationProtocolDatagramDirection, datagram []byte) {
	d.datagrams = append(d.datagrams, captureDatagram{phase: phase, direction: direction, hex: hex.EncodeToString(datagram)})
}

// TestRoundTripRecordsTxRxAndPhaseBoundaries proves the UDP exchange records
// the TX datagram before the write, every RX datagram immediately after the
// read (including ignored ones), and phase begin/end boundaries, without
// altering the returned response.
func TestRoundTripRecordsTxRxAndPhaseBoundaries(t *testing.T) {
	serverConn, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 0})
	if err != nil {
		t.Fatalf("listen udp: %v", err)
	}
	defer serverConn.Close()
	serverAddr := serverConn.LocalAddr().(*net.UDPAddr)

	go func() {
		buf := make([]byte, 4096)
		for {
			n, client, err := serverConn.ReadFrom(buf)
			if err != nil {
				return
			}
			// Echo a valid-looking response so the classifier accepts it.
			response := append([]byte{0x99}, buf[:n]...)
			if _, err := serverConn.WriteTo(response, client); err != nil {
				return
			}
		}
	}()

	serverIP, ok := netip.AddrFromSlice(serverAddr.IP.To4())
	if !ok {
		t.Fatalf("cannot parse server IP %v", serverAddr.IP)
	}
	ex, err := openUDPExchange(t.Context(), "", [4]byte{127, 0, 0, 1}, settings.LocalPort{Mode: settings.LocalPortSystemAssigned}, serverIP, uint16(serverAddr.Port))
	if err != nil {
		t.Fatalf("openUDPExchange: %v", err)
	}
	defer ex.close()

	sink := &captureDiagnostics{}
	classify := func(datagram []byte) (exchangeResponse, error) {
		// Accept the echoed response marker.
		if len(datagram) > 0 && datagram[0] == 0x99 {
			return responseAccept, nil
		}
		return responseIgnore, nil
	}

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	request := []byte{0x01, 0x02, 0x03}
	resp, failure := ex.roundTrip(ctx, 500*time.Millisecond, request, classify, phaseChallenge, sink)
	if failure != nil {
		t.Fatalf("roundTrip failure: %v", failure)
	}
	if len(resp) == 0 || resp[0] != 0x99 {
		t.Fatalf("roundTrip response = %v, want echoed response", resp)
	}

	if len(sink.datagrams) < 2 {
		t.Fatalf("expected at least TX+RX datagrams, got %d", len(sink.datagrams))
	}
	tx := sink.datagrams[0]
	if tx.direction != protocol.DatagramDirectionTx || tx.phase != phaseChallenge || tx.hex != "010203" {
		t.Errorf("TX datagram = %+v, want tx/challenge/010203", tx)
	}
	rx := sink.datagrams[1]
	if rx.direction != protocol.DatagramDirectionRx || rx.phase != phaseChallenge {
		t.Errorf("RX datagram = %+v, want rx/challenge", rx)
	}
	if rx.hex != "99010203" {
		t.Errorf("RX datagram hex = %q, want 99010203", rx.hex)
	}
	if len(sink.phases) < 2 || sink.phases[0] != "challenge:begin" || sink.phases[len(sink.phases)-1] != "challenge:end" {
		t.Errorf("phase boundaries = %v, want begin..end", sink.phases)
	}
}

func TestRoundTripEndsPhaseOnReadTimeout(t *testing.T) {
	serverConn, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 0})
	if err != nil {
		t.Fatalf("listen udp: %v", err)
	}
	defer serverConn.Close()
	serverAddr := serverConn.LocalAddr().(*net.UDPAddr)
	serverIP, ok := netip.AddrFromSlice(serverAddr.IP.To4())
	if !ok {
		t.Fatalf("cannot parse server IP %v", serverAddr.IP)
	}
	ex, err := openUDPExchange(t.Context(), "", [4]byte{127, 0, 0, 1}, settings.LocalPort{Mode: settings.LocalPortSystemAssigned}, serverIP, uint16(serverAddr.Port))
	if err != nil {
		t.Fatalf("openUDPExchange: %v", err)
	}
	defer ex.close()

	sink := &captureDiagnostics{}
	_, failure := ex.roundTrip(
		context.Background(),
		10*time.Millisecond,
		[]byte{0x01},
		func([]byte) (exchangeResponse, error) { return responseAccept, nil },
		phaseChallenge,
		sink,
	)
	if failure == nil {
		t.Fatal("roundTrip expected timeout failure")
	}
	want := []string{"challenge:begin", "challenge:end"}
	if len(sink.phases) != len(want) || sink.phases[0] != want[0] || sink.phases[1] != want[1] {
		t.Errorf("phase boundaries = %v, want %v", sink.phases, want)
	}
}

type captureNetworkFailure = protocol.AuthenticationProtocolNetworkFailure

func (d *captureDiagnostics) NetworkFailure(failure protocol.AuthenticationProtocolNetworkFailure) {
	d.networkFailures = append(d.networkFailures, failure)
}

func TestNetworkFailureExtractsWrappedErrnoWithoutErrorText(t *testing.T) {
	for _, tc := range []struct {
		err  error
		want uint64
	}{
		{&net.OpError{Op: "dial", Err: &os.SyscallError{Syscall: "bind", Err: syscall.Errno(10013)}}, 10013},
		{fmt.Errorf("private-address: %w", syscall.Errno(10048)), 10048},
		{errors.New("private error text"), 0},
	} {
		d := &captureDiagnostics{}
		recordNetworkFailure(d, "open_socket", tc.err)
		if len(d.networkFailures) != 1 || (d.networkFailures[0].Operation != "open_socket" || d.networkFailures[0].SystemCode != tc.want) {
			t.Fatalf("diagnostics = %+v", d.networkFailures)
		}
	}
}

func TestNetworkFailureIncludesSafeCallAndSocketEndpoints(t *testing.T) {
	for _, call := range []string{"bind", "connect", "wsaioctl", "private-secret-call"} {
		d := &captureDiagnostics{}
		cause := &net.OpError{Op: "dial", Source: &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 61440}, Addr: &net.UDPAddr{IP: net.IPv4(127, 0, 0, 2), Port: 61440}, Err: &os.SyscallError{Syscall: call, Err: syscall.Errno(10013)}}
		recordNetworkFailure(d, "open_socket", cause)
		got := d.networkFailures[0]
		wantCall := call
		if call == "private-secret-call" {
			wantCall = "unknown"
		}
		if got.SystemCall != wantCall || got.LocalEndpoint.String() != "127.0.0.1:61440" || got.RemoteEndpoint.String() != "127.0.0.2:61440" {
			t.Fatalf("failure=%+v", got)
		}
	}
}

func TestNetworkFailureCloseAndDeadlineEndpointShapes(t *testing.T) {
	local := &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 12345}
	remote := &net.UDPAddr{IP: net.IPv4(127, 0, 0, 2), Port: 61440}
	for _, operation := range []string{"close_socket", "set_deadline"} {
		cause := &net.OpError{Op: "close", Source: local, Addr: remote, Err: syscall.Errno(10038)}
		if operation == "set_deadline" {
			cause.Source = nil
			cause.Addr = local
		}
		d := &captureDiagnostics{}
		recordNetworkFailure(d, operation, cause)
		failure := d.networkFailures[0]
		if failure.LocalEndpoint.String() != "127.0.0.1:12345" {
			t.Fatalf("wrong local endpoint: %+v", failure)
		}
		if operation == "close_socket" && failure.RemoteEndpoint.String() != "127.0.0.2:61440" {
			t.Fatalf("wrong remote endpoint: %+v", failure)
		}
	}
}

func TestNetworkFailureMarksDeadlineWithoutRawText(t *testing.T) {
	d := &captureDiagnostics{}
	recordNetworkFailure(d, "read", &net.OpError{Op: "read", Err: os.ErrDeadlineExceeded})
	if len(d.networkFailures) != 1 || !d.networkFailures[0].TimedOut || d.networkFailures[0].SystemCode != 0 {
		t.Fatalf("deadline=%+v", d.networkFailures)
	}
}

type capturedDecision struct {
	name  string
	value int
}

func (d *captureDiagnostics) DecisionEvent(name string, value int) {
	d.decisions = append(d.decisions, capturedDecision{name, value})
}

func TestLoginDecisionRecordsOnlyAcceptedChallengeFeaturesAndRejectionCode(t *testing.T) {
	for _, tc := range []struct {
		name         string
		experimental bool
		replySize    int
		extension    uint16
		pingFlag     uint16
		wantPassword int
		wantPing     int
	}{
		{"default unclassified layout", false, 44, 0x1234, 0x8000, 0, 0},
		{"experimental short reply", true, 24, 0x1234, 0, 2, 0},
		{"experimental stale flags ignored", true, 44, 0, 0, 1, 1},
		{"experimental set ping flag", true, 44, 0, 0x8000, 1, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			peer := newTestPeer(t, func(req []byte) [][]byte {
				if req[0] == 1 {
					reply := make([]byte, tc.replySize)
					reply[0] = 2
					copy(reply[1:4], req[1:4])
					binary.LittleEndian.PutUint16(reply[8:10], tc.extension)
					if len(reply) >= 44 {
						binary.LittleEndian.PutUint16(reply[42:44], tc.pingFlag)
						if tc.experimental {
							stale := append([]byte(nil), reply...)
							stale[1] ^= 1
							stale[9], stale[43] = 1, 0x80
							return [][]byte{stale, reply}
						}
					}
					return [][]byte{reply}
				}
				if isLoginReq(req) {
					reply := peerLoginRejection(0x03)
					copy(reply[5:], "fictional private detail")
					return [][]byte{reply}
				}
				return nil
			})
			sink := &captureDiagnostics{}
			run := buildTestRun(t, peer, defaultTestDurations(), testCredential()).(*d520Run)
			rejection := "login_rejection_default"
			if tc.experimental {
				run = experimentalTestRun(t, peer, defaultTestDurations())
				rejection = "login_rejection"
			}
			run.diagnostics = sink
			failure := run.Execute(t.Context(), newRecordingObserver(peer))
			if failure == nil || failure.Code != "credential_invalid" || countOps(peer.requestOpNames(), "login") != 1 {
				t.Fatal("observing decisions changed rejection or login count")
			}
			want := []capturedDecision{
				{"challenge_password_extension_indicator", tc.wantPassword},
				{"challenge_ping_indicator", tc.wantPing},
				{rejection, 3},
			}
			if tc.experimental {
				want = append(want, capturedDecision{"login_rejection_detail_length", 27}, capturedDecision{"login_rejection_class", 1})
			}
			if !reflect.DeepEqual(sink.decisions, want) {
				t.Fatalf("safe decisions = %+v, want %+v", sink.decisions, want)
			}
		})
	}
}
