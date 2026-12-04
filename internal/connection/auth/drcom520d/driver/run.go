package driver

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"sidravia/internal/connection/auth/internal/boundudp"
	"sidravia/internal/connection/auth/internal/serveraddress"
	"time"

	protocol "sidravia/internal/connection/auth/protocol"
)

// drcom520dRun is the immutable, cancellable blocking DrCOM520D Run. Each Execute
// creates fresh per-call execution state and owns one UDP socket for the
// duration of that call.
type drcom520dRun struct {
	definition  runDefinition
	diagnostics protocol.AuthenticationProtocolDiagnostics
}

// execution holds the per-call transient state owned by one Execute: the login
// salt, Auth Info, KA2 Tail and serial, the set of already-sent KA exchanges,
// and the current socket. Nothing here is shared across calls or stored on the
// immutable run definition.
type execution struct {
	definition  runDefinition
	observer    protocol.AuthenticationProtocolRunObserver
	exchange    *udpExchange
	diagnostics protocol.AuthenticationProtocolDiagnostics

	salt        [4]byte
	authInfo    [16]byte
	hasAuthInfo bool

	tail   [4]byte
	serial byte

	ka1Sent bool
	ka2Sent map[byte]ka2Exchange
}

func newExecution(definition runDefinition, observer protocol.AuthenticationProtocolRunObserver, diagnostics protocol.AuthenticationProtocolDiagnostics) *execution {
	return &execution{
		definition:  definition,
		observer:    observer,
		diagnostics: diagnostics,
		ka2Sent:     make(map[byte]ka2Exchange),
	}
}

// Execute runs the blocking DrCOM520D lifecycle: Challenge, Login (with bounded
// server-busy retry), KA1 + KA2 1-1-3 bootstrap, one
// AuthenticationEstablished notification, then periodic KA1 + KA2 1-3
// heartbeats. It returns nil on cancellation after the requested cleanup, or a
// stable public failure on any protocol failure.
func (r *drcom520dRun) Execute(ctx context.Context, observer protocol.AuthenticationProtocolRunObserver) (result *protocol.AuthenticationProtocolRunFailure) {
	exec := newExecution(r.definition, observer, r.diagnostics)
	cfg := r.definition.cfg
	remoteIP, source, err := serveraddress.Resolve(ctx, net.DefaultResolver.LookupNetIP, cfg.ServerHostname, cfg.ServerAddress, cfg.ChallengeTimeout)
	if err != nil {
		if ctx.Err() != nil {
			return exec.finalize(ctx, nil)
		}
		return networkIOError("resolve server", err).toFailure()
	}
	recordDecision(r.diagnostics, "server_address_"+source, 1)
	ex, err := openUDPExchange(ctx, r.definition.interfaceID, r.definition.socketSourceIPv4, r.definition.cfg.LocalPort, remoteIP, cfg.ServerPort)
	if err != nil {
		if ctx.Err() != nil {
			return exec.finalize(ctx, nil)
		}
		recordNetworkFailure(r.diagnostics, "open_socket", err)
		if errors.Is(err, boundudp.AddressInUse) {
			return (&runError{operation: "open socket", kind: kindEndpointInUse, cause: err}).toFailure()
		}
		return networkIOError("open socket", err).toFailure()
	}
	networkObserver, observesNetwork := observer.(protocol.AuthenticationProtocolRunNetworkObserver)
	openingAccepted := false
	defer func() {
		closeErr := ex.close()
		if closeErr != nil {
			recordNetworkFailure(r.diagnostics, "close_socket", closeErr)
		}
		if openingAccepted {
			networkObserver.ProtocolSocketClosed(closeErr == nil)
		}
		if closeErr != nil {
			if result == nil {
				result = networkIOError("close socket", closeErr).toFailure()
			} else {
				result.DiagnosticCause = errors.Join(result.DiagnosticCause, closeErr)
			}
		}
	}()
	exec.exchange = ex
	if observesNetwork {
		local := ex.conn.LocalAddr().(*net.UDPAddr).AddrPort()
		remote := ex.conn.RemoteAddr().(*net.UDPAddr).AddrPort()
		local = netip.AddrPortFrom(local.Addr().Unmap(), local.Port())
		remote = netip.AddrPortFrom(remote.Addr().Unmap(), remote.Port())
		if err := networkObserver.ProtocolSocketOpened(local, remote); err != nil {
			return contractViolationError("socket observation", err).toFailure()
		}
		openingAccepted = true
	}

	var failure *runError
	loginCtx := ctx

	if failure = exec.challenge(loginCtx); failure == nil {
		if failure = exec.login(loginCtx); failure == nil {
			if failure = exec.bootstrap(loginCtx); failure == nil {
				failure = exec.heartbeatLoop(ctx)
			}
		}
	}
	return exec.finalize(ctx, failure)
}

// challenge requests the initial salt used by Login.
func (exec *execution) challenge(ctx context.Context) *runError {
	salt, failure := exec.requestChallenge(ctx, exec.definition.cfg.ChallengeTimeout, false)
	if failure != nil {
		return failure
	}
	exec.salt = salt
	return nil
}

// requestChallenge sends one Challenge request and returns the response salt.
// The classifier accepts only a valid Challenge response; any other datagram
// fails the exchange.
func (exec *execution) requestChallenge(ctx context.Context, timeout time.Duration, duringLogout bool) ([4]byte, *runError) {
	seed := randomChallengeSeed()
	cfg := exec.definition.cfg

	req := buildChallengeRequest(seed, cfg.ChallengePadding)

	classify := func(datagram []byte) (exchangeResponse, error) {
		// Cancellation can leave a heartbeat reply queued on this Run's socket.
		if duringLogout && isCompleteKA1Response(datagram) {
			return responseIgnore, nil
		}

		if _, err := parseChallengeResponse(datagram); err != nil {
			return 0, err
		}
		return responseAccept, nil
	}
	resp, failure := exec.exchange.roundTrip(ctx, timeout, req, classify, phaseChallenge, exec.diagnostics)
	if failure != nil {
		return [4]byte{}, failure
	}
	parsed, _ := parseChallengeResponse(resp)

	exec.recordChallengeFeatures(resp)
	return parsed.salt, nil
}

// login sends the Login request and handles server-busy retry. busyMaxAttempts
// counts the initial request; only rejection code 0x02 sleeps a cancellable
// random backoff in the configured inclusive range and retries with the same
// request. Other rejection codes return immediately.
func (exec *execution) login(ctx context.Context) *runError {
	in := exec.definition.login
	in.authExtTail = randomAuthExtTail()
	loginReq, err := buildLoginRequest(in, exec.salt)
	if err != nil {
		return contractViolationError("login build", err)
	}
	classify := func(datagram []byte) (exchangeResponse, error) {
		if _, err := parseLoginResponse(datagram); err != nil {
			return 0, err
		}
		return responseAccept, nil
	}

	maxAttempts := exec.definition.cfg.BusyMaxAttempts
	for attempt := 0; attempt < maxAttempts; attempt++ {
		resp, failure := exec.exchange.roundTrip(ctx, exec.definition.cfg.LoginTimeout, loginReq, classify, phaseLogin, exec.diagnostics)
		if failure != nil {
			return failure
		}
		parsed, _ := parseLoginResponse(resp)
		switch parsed.kind {
		case loginResponseSuccess:
			exec.authInfo = parsed.authInfo
			exec.hasAuthInfo = true

			return nil
		case loginResponseRejection:

			recordDecision(exec.diagnostics, "login_rejection_default", int(parsed.code))

			if parsed.code != 0x02 {
				return rejectionError("login", parsed.code, nil)
			}
			if attempt+1 >= maxAttempts {
				return serverBusyExhaustedError("login", nil)
			}
			backoff := randomBackoff(exec.definition.cfg.BusyBackoffMin, exec.definition.cfg.BusyBackoffMax)
			if !sleepCancellable(ctx, backoff) {
				return networkTimeoutError("login busy backoff", ctx.Err())
			}
		}
	}
	return serverBusyExhaustedError("login", nil)
}

// bootstrap runs the initial KA1 + KA2 1-1-3 sequence and notifies the
// observer exactly once that authentication is established.
func (exec *execution) bootstrap(ctx context.Context) *runError {
	if failure := exec.sendKA1(ctx, phaseBootstrapKA1); failure != nil {
		return failure
	}
	if failure := exec.sendKA2(ctx, ka2Type1, true, phaseBootstrapKA2); failure != nil {
		return failure
	}

	if failure := exec.sendKA2(ctx, ka2Type1, false, phaseBootstrapKA2); failure != nil {
		return failure
	}

	if failure := exec.sendKA2(ctx, ka2Type3, false, phaseBootstrapKA2); failure != nil {
		return failure
	}
	exec.observer.AuthenticationEstablished()
	return nil
}

// finalize maps the outcome to a public failure. On cancellation it performs
// the requested cleanup. Successful cleanup returns nil; failed cleanup
// returns a stable internal failure for Session diagnostics, while Session
// still treats the authoritative cancellation as a successful stop. On a
// protocol failure after Auth Info was supplied it first attempts bounded
// best-effort Logout, retaining any cleanup failure only in the diagnostic
// cause without changing the original code, description or handling
// recommendation.
func (exec *execution) finalize(ctx context.Context, failure *runError) *protocol.AuthenticationProtocolRunFailure {
	if cause := context.Cause(ctx); cause != nil {
		var cancellation protocol.AuthenticationProtocolRunCancellationCause
		if errors.As(cause, &cancellation) &&
			cancellation.CleanupRequirement == protocol.TerminateWithBestEffortLogout &&
			exec.hasAuthInfo {
			if cleanupFailure := exec.bestEffortLogout(); cleanupFailure != nil {
				return cleanupError("logout", cleanupFailure).toFailure()
			}
		}
		return nil
	}
	if failure == nil {
		return contractViolationError("execute", errors.New("run ended without cancellation or failure")).toFailure()
	}
	if exec.hasAuthInfo && failure.kind != kindServerReset && failure.kind != kindServerOffline {
		if cleanupFailure := exec.bestEffortLogout(); cleanupFailure != nil {
			if failure.cause != nil {
				failure.cause = fmt.Errorf("%w; best-effort logout also failed: %v", failure.cause, cleanupFailure)
			} else {
				failure.cause = fmt.Errorf("best-effort logout also failed: %v", cleanupFailure)
			}
		}
	}
	return failure.toFailure()
}

// bestEffortLogout performs bounded best-effort cleanup using an independent
// context (never the already cancelled execution context). It requests a fresh
// Challenge for a fresh salt, falls back to the saved login salt if that
// fails, then sends one Logout and optionally accepts its ACK. It never blocks
// beyond these two bounded exchanges.
func (exec *execution) bestEffortLogout() *runError {
	logoutCtx := context.Background()

	salt, challengeFailure := exec.requestChallenge(logoutCtx, exec.definition.cfg.LogoutTimeout, true)
	if challengeFailure != nil {
		salt = exec.salt
	}
	logoutReq, err := buildLogoutRequest(exec.definition.login, salt, exec.authInfo)
	if err != nil {
		return contractViolationError("logout build", err)
	}
	classify := func(datagram []byte) (exchangeResponse, error) {
		if isCompleteKA1Response(datagram) {
			return responseIgnore, nil
		}
		if len(datagram) > 0 && datagram[0] == 2 {
			if _, err := parseChallengeResponse(datagram); err == nil {
				return responseIgnore, nil
			}
		}

		if err := parseLogoutACK(datagram); err != nil {
			return 0, err
		}
		return responseAccept, nil
	}
	_, failure := exec.exchange.roundTrip(logoutCtx, exec.definition.cfg.LogoutTimeout, logoutReq, classify, phaseLogout, exec.diagnostics)
	return failure
}

// sleepCancellable sleeps for d but returns false immediately if ctx is
// cancelled.
func sleepCancellable(ctx context.Context, d time.Duration) bool {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-timer.C:
		return true
	case <-ctx.Done():
		return false
	}
}

// challengeSeedOffsetMin and challengeSeedOffsetMax are the inclusive bounds of
// the random offset added to the timestamp seconds when forming the Challenge
// seed, matching the audited Drcom-CLI behavior. The offset is sampled from
// [challengeSeedOffsetMin, challengeSeedOffsetMax].
const (
	challengeSeedOffsetMin = 0x0f
	challengeSeedOffsetMax = 0xff
)

// projectChallengeSeed returns the little-endian Challenge seed
// (timestamp_seconds + randomOffset) % 0xFFFF. It is a private pure projection
// with no randomness source of its own; randomChallengeSeed supplies the offset
// sampled from [challengeSeedOffsetMin, challengeSeedOffsetMax]. Tests exercise
// both inclusive endpoints and timestamp wraparound directly.
func projectChallengeSeed(timestamp int64, randomOffset int) uint16 {
	return uint16((timestamp + int64(randomOffset)) % 0xFFFF)
}

// randomChallengeSeedOffset samples an offset from the inclusive range
// [challengeSeedOffsetMin, challengeSeedOffsetMax] using standard-library
// randomness. The entropy fallback stays inside the same range.
func randomChallengeSeedOffset() int {
	var buf [1]byte
	if _, err := rand.Read(buf[:]); err != nil {
		return challengeSeedOffsetMin
	}
	span := challengeSeedOffsetMax - challengeSeedOffsetMin + 1
	return challengeSeedOffsetMin + int(buf[0])%span
}

// randomChallengeSeed returns the LE u16 Challenge seed
// (timestamp_seconds + random_offset) % 0xFFFF, with random_offset sampled
// from [challengeSeedOffsetMin, challengeSeedOffsetMax].
func randomChallengeSeed() uint16 {
	return projectChallengeSeed(time.Now().Unix(), randomChallengeSeedOffset())
}

// randomAuthExtTail returns the two-byte Login auth-extension tail.
func randomAuthExtTail() [2]byte {
	var tail [2]byte
	if _, err := rand.Read(tail[:]); err != nil {
		return [2]byte{0x12, 0x34}
	}
	return tail
}

// randomBackoff returns a random duration in the inclusive range [min, max].
func randomBackoff(min, max time.Duration) time.Duration {
	if max <= min {
		return min
	}
	var buf [8]byte
	if _, err := rand.Read(buf[:]); err != nil {
		return min
	}
	return projectBackoff(binary.BigEndian.Uint64(buf[:]), min, max)
}

// projectBackoff maps a supplied uint64 sample into the closed duration
// interval [min, max], so every integer nanosecond in that interval is
// reachable. It is deterministic and has no randomness source of its own;
// randomBackoff supplies the sample. When max <= min it returns min.
func projectBackoff(sample uint64, min, max time.Duration) time.Duration {
	if max <= min {
		return min
	}
	span := uint64(max-min) + 1
	return min + time.Duration(sample%span)
}
