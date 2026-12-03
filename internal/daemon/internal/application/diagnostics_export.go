package application

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"runtime"
	"time"

	"sidravia/internal/connection/auth/protocol"
	"sidravia/internal/connection/binding"
	connectionconfig "sidravia/internal/connection/config"
	"sidravia/internal/connection/environment"
	"sidravia/internal/daemon/internal/session"
	"sidravia/internal/ipc/contract"
)

// ExportDiagnostics collects sequential per-owner observations. The operation
// lock serializes application intents, not the independently advancing actors.
// Only the curated contract is serialized; source DTOs never enter the artifact.
func (application *Application) ExportDiagnostics(ctx context.Context, productVersion, buildID string) (contract.DiagnosticsExportResult, error) {
	if ctx == nil {
		return contract.DiagnosticsExportResult{}, errors.New("diagnostic export context is required")
	}
	if ctx.Err() != nil {
		return contract.DiagnosticsExportResult{}, errors.Join(ctx.Err(), context.Cause(ctx))
	}
	application.operationMu.Lock()
	defer application.operationMu.Unlock()
	values, err := application.catalog.List(ctx)
	if err != nil {
		return contract.DiagnosticsExportResult{}, fmt.Errorf("diagnostic export catalog: %w", errors.Join(err, context.Cause(ctx)))
	}
	catalog, err := application.diagnosticCatalog(ctx, values, string(application.catalog.StorageProtection()))
	if err != nil {
		return contract.DiagnosticsExportResult{}, err
	}
	snapshots, err := application.supervisor.List(ctx)
	if err != nil {
		return contract.DiagnosticsExportResult{}, fmt.Errorf("diagnostic export sessions: %w", errors.Join(err, context.Cause(ctx)))
	}
	total, err := diagnosticCount(uint64(len(snapshots)))
	if err != nil {
		return contract.DiagnosticsExportResult{}, err
	}
	sessions := contract.DiagnosticExportSessions{TotalCount: total, Truncated: len(snapshots) > contract.MaximumDiagnosticSessionItems, Items: []contract.DiagnosticExportSession{}}
	count := len(snapshots)
	if count > contract.MaximumDiagnosticSessionItems {
		count = contract.MaximumDiagnosticSessionItems
	}
	for _, snapshot := range snapshots[:count] {
		paired, err := application.supervisor.GetDiagnosticSnapshot(ctx, snapshot.AuthenticationSessionID)
		if err != nil {
			return contract.DiagnosticsExportResult{}, fmt.Errorf("diagnostic export actor: %w", errors.Join(err, context.Cause(ctx)))
		}
		sessions.Items = append(sessions.Items, diagnosticSession(paired, application.cleanupRequired(snapshot.AuthenticationSessionID)))
	}
	snapshot, available, err := application.supervisor.LatestSystemNetworkSnapshot(ctx)
	if err != nil {
		return contract.DiagnosticsExportResult{}, fmt.Errorf("diagnostic export network: %w", errors.Join(err, context.Cause(ctx)))
	}
	network, err := diagnosticNetwork(snapshot, available)
	if err != nil {
		return contract.DiagnosticsExportResult{}, err
	}
	if ctx.Err() != nil {
		return contract.DiagnosticsExportResult{}, errors.Join(ctx.Err(), context.Cause(ctx))
	}
	result := contract.DiagnosticsExportResult{SchemaVersion: 1, GeneratedAt: time.Now().UTC().Format(time.RFC3339Nano), ProductVersion: diagnosticMetadata(productVersion), BuildID: diagnosticMetadata(buildID), OperatingSystem: diagnosticCategory(runtime.GOOS, "windows", "linux", "darwin"), Architecture: diagnosticCategory(runtime.GOARCH, "amd64", "arm64", "386"), Network: network, Catalog: catalog, Sessions: sessions}
	return result, nil
}
func diagnosticMetadata(text string) string {
	if contract.ValidDiagnosticMetadata(text) {
		return text
	}
	return "unknown"
}
func diagnosticCategory(value string, allowed ...string) string {
	for _, item := range allowed {
		if value == item {
			return value
		}
	}
	return "other"
}
func diagnosticCount(count uint64) (uint32, error) {
	if count > uint64(^uint32(0)) {
		return 0, errors.New("diagnostic count exceeds limit")
	}
	return uint32(count), nil
}
func (application *Application) diagnosticCatalog(ctx context.Context, values []connectionconfig.Configuration, protection string) (contract.DiagnosticExportCatalog, error) {
	result := contract.DiagnosticExportCatalog{StorageProtection: protection}
	if protection != "protected" && protection != "unprotected" {
		return result, errors.New("unsupported diagnostic storage protection")
	}
	total, err := diagnosticCount(uint64(len(values)))
	if err != nil {
		return result, err
	}
	result.TotalConfigurations = total
	ordinary := application.catalog.OrdinaryAutomation()
	for _, value := range values {
		row, err := application.describeConfiguration(ctx, value)
		if err != nil {
			return result, err
		}
		switch row.RuntimeAvailability {
		case ConfigurationRuntimeAvailable:
			result.AvailableConfigurations++
		case ConfigurationRuntimeProfileUnavailable:
			result.ProfileUnavailableConfigurations++
		case ConfigurationRuntimeProtocolUnavailable:
			result.ProtocolUnavailableConfigurations++
		case ConfigurationRuntimeOverrideInvalid:
			result.OverrideInvalidConfigurations++
		default:
			return result, errors.New("unsupported diagnostic availability")
		}
		autoLogin, autoReconnect := value.AutoLogin, value.AutoReconnect
		if !application.multiSession {
			autoLogin = ordinary.AutoLogin && ordinary.SelectedConfigurationID == value.ConfigurationID
			autoReconnect = ordinary.AutoReconnect
		}
		if autoLogin {
			result.AutoLoginConfigurations++
		}
		if autoReconnect {
			result.AutoReconnectConfigurations++
		}
		switch value.NetworkBindingPolicy.Mode {
		case binding.AutomaticallySelectLatestAvailable:
			result.AutomaticBindingConfigurations++
		case binding.ExplicitInterfaceAndLocalIPv4:
			result.ExplicitBindingConfigurations++
		default:
			return result, errors.New("unsupported diagnostic binding mode")
		}
	}
	// Historic catalogs may have several login flags. There is no unique
	// target to report, and schema 1 allows at most one.
	if result.AutoLoginConfigurations > 1 {
		result.AutoLoginConfigurations = 0
	}
	return result, nil
}
func diagnosticNetwork(snapshot environment.Snapshot, available bool) (contract.DiagnosticExportNetwork, error) {
	result := contract.DiagnosticExportNetwork{Available: available}
	if !available {
		return result, nil
	}
	projection := networkInterfacesResult(snapshot, available)
	ifaceCount, err := diagnosticCount(uint64(len(projection.Interfaces)))
	if err != nil {
		return result, err
	}
	var addresses, up, automatic, explicit uint64
	for _, iface := range projection.Interfaces {
		if iface.OperationalState == "up" {
			up++
		}
		addresses += uint64(len(iface.IPv4Assignments))
		if addresses > uint64(^uint32(0)) {
			return result, errors.New("diagnostic count exceeds limit")
		}
		for _, assignment := range iface.IPv4Assignments {
			if assignment.AutomaticCandidate {
				automatic++
			}
			if assignment.ExplicitBindable {
				explicit++
			}
		}
	}
	addressCount, err := diagnosticCount(addresses)
	if err != nil {
		return result, err
	}
	upCount, err := diagnosticCount(up)
	if err != nil {
		return result, err
	}
	automaticCount, err := diagnosticCount(automatic)
	if err != nil {
		return result, err
	}
	explicitCount, err := diagnosticCount(explicit)
	if err != nil {
		return result, err
	}
	result.InterfaceCount, result.IPv4AssignmentCount = &ifaceCount, &addressCount
	result.UpInterfaceCount, result.AutomaticCandidateCount, result.ExplicitBindableCount = &upCount, &automaticCount, &explicitCount
	return result, nil
}
func diagnosticSession(paired session.DiagnosticSnapshot, cleanupRequired bool) contract.DiagnosticExportSession {
	snapshot := paired.Snapshot
	reason := "none"
	if snapshot.StateReason != nil {
		reason = diagnosticCategory(snapshot.StateReason.Code, session.StateReasonCodeNetworkBindingUnavailable, session.StateReasonCodeNetworkUnavailable, session.StateReasonCodeRuntimeDefinitionUnavailable, session.StateReasonCodeProtocolRunCreationFailed, session.StateReasonCodeProtocolRunFailed, session.StateReasonCodeProtocolContractViolated, session.StateReasonCodeAutomaticReconnectDisabled, session.StateReasonCodeProtocolRecoveryExhausted)
	}
	failure, recovery := "none", "none"
	if snapshot.LastAuthenticationFailure != nil {
		failure = diagnosticFailureCategory(string(snapshot.LastAuthenticationFailure.Code))
		recovery = diagnosticCategory(string(snapshot.LastAuthenticationFailure.HandlingRecommendation), string(protocol.RetryAfterStandardDelay), string(protocol.RetryAfterExtendedDelay), string(protocol.RetryAfterBoundedRecovery), string(protocol.BlockUntilExplicitRestartOrRelevantInputChange))
	}
	return contract.DiagnosticExportSession{FailureCategory: failure, RecoveryRecommendation: recovery, CleanupRequired: cleanupRequired, State: diagnosticCategory(string(snapshot.State), string(session.Suspended), string(session.WaitingForNetwork), string(session.Authenticating), string(session.Authenticated), string(session.WaitingBeforeRetry), string(session.BlockedByError), string(session.Stopping)), Intent: diagnosticCategory(string(snapshot.Intent), string(session.MaintainAuthentication), string(session.SuspendAuthentication)), ReasonCode: reason, SelectedBinding: snapshot.SelectedNetworkBinding != nil, ProtocolSocketState: diagnosticCategory(string(paired.ProtocolSocket.State), string(session.ProtocolSocketNotObserved), string(session.ProtocolSocketOpen), string(session.ProtocolSocketClosed), string(session.ProtocolSocketCloseFailed), string(session.ProtocolSocketCloseUnconfirmed))}
}

// Map account-specific outcomes to a single safe category; unknown codes never
// become artifact text. Recovery is independently projected from the actor.
func diagnosticFailureCategory(code string) string {
	switch code {
	case "quota_exceeded", "account_suspended", "account_expired", "too_many_addresses", "server_session_reset", "server_session_ended", "credential_invalid", "session_in_use", "insufficient_funds", "account_frozen", "too_many_sessions", "authentication_rejected":
		return "authentication_rejected"
	case "binding_ip_mismatch", "binding_mac_mismatch", "binding_pair_mismatch", "dhcp_required":
		return "binding_rejected"
	case "network_io_failed", "local_endpoint_in_use":
		return "network_io_failure"
	case "negotiation_unsupported", "incompatible_version":
		return "protocol_incompatible"
	case "protocol_run_creation_failed", "run_creation_failed":
		return "run_creation_failed"
	case "runtime_definition_unavailable":
		return "runtime_definition_unavailable"
	default:
		return diagnosticCategory(code, "network_timeout", "server_busy", "protocol_response_invalid", "protocol_contract_violated", "logout_cleanup_failed")
	}
}
func dispatchDiagnosticsExport(application *Application, productVersion, buildID string, ctx context.Context, method string, payload json.RawMessage) (json.RawMessage, *contract.Error) {
	if method != contract.MethodDiagnosticsExport {
		return nil, &contract.Error{Code: contract.ErrorCodeUnknownMethod, Message: "unsupported diagnostic method"}
	}
	if err := contract.DecodeDiagnosticsExportPayload(payload); err != nil {
		return nil, &contract.Error{Code: contract.ErrorCodeInvalidArgument, Message: "malformed diagnostic payload"}
	}
	value, err := application.ExportDiagnostics(ctx, productVersion, buildID)
	if err != nil {
		return nil, &contract.Error{Code: contract.ErrorCodeInternalError, Message: "diagnostic export failed"}
	}
	raw, err := contract.MarshalDiagnosticsExportResult(value)
	if err != nil {
		return nil, &contract.Error{Code: contract.ErrorCodeInternalError, Message: "diagnostic export failed"}
	}
	return raw, nil
}
