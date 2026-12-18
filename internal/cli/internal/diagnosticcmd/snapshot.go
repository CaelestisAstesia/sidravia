package diagnosticcmd

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"time"

	"sidravia/internal/cli/internal/daemonconn"
	"sidravia/internal/cli/internal/terminal"
	"sidravia/internal/ipc/contract"
)

func collectDiagnosticSnapshot(connection daemonconn.Client, timeout time.Duration) ([]byte, error) {
	statusWire, err := daemonconn.CallQuery(connection, timeout, contract.MethodDaemonStatus)
	if err != nil {
		return nil, terminal.Failure("读取后台状态失败", err)
	}
	var status contract.StatusResult
	if err := json.Unmarshal(statusWire, &status); err != nil || status.PID <= 0 ||
		status.ProductVersion == "" || status.BuildID == "" || status.Status == "" ||
		(status.Mode != "headless" && status.Mode != "desktop" && status.Mode != "systemd") {
		return nil, terminal.Failure("解码后台状态失败", errors.New("invalid daemon status"))
	}

	configurationContext, cancel := context.WithTimeout(context.Background(), timeout)
	configurations, err := daemonconn.ReadConfigurations(configurationContext, connection)
	cancel()
	if err != nil {
		return nil, terminal.Failure("读取诊断配置列表失败", err)
	}

	sessionWire, err := daemonconn.CallQuery(connection, timeout, contract.MethodSessionList)
	if err != nil {
		return nil, terminal.Failure("读取诊断会话列表失败", err)
	}
	sessions, err := contract.DecodeSessionListResult(sessionWire)
	if err != nil {
		return nil, terminal.Failure("解码诊断会话列表失败", err)
	}

	networkWire, err := daemonconn.CallQuery(connection, timeout, contract.MethodNetworkInterfaces)
	if err != nil {
		return nil, terminal.Failure("读取诊断网络状态失败", err)
	}
	network, err := contract.DecodeNetworkInterfacesResult(networkWire)
	if err != nil {
		return nil, terminal.Failure("解码诊断网络状态失败", err)
	}

	artifact, err := json.MarshalIndent(diagnosticSnapshot(time.Now(), status, configurations.Configurations, sessions, network), "", "  ")
	if err != nil {
		return nil, terminal.Failure("编码运行状态快照失败", err)
	}
	return artifact, nil
}

type diagnosticFields = map[string]any

// Keep this artifact projection in sync with runtime_snapshot.dart. Only named
// public fields are copied. Free-text causes and protocol data stay at source.
func diagnosticSnapshot(capturedAt time.Time, daemon contract.StatusResult, configurations []contract.ConfigurationResult, sessions contract.SessionListResult, network contract.NetworkInterfacesResult) diagnosticFields {
	configRows := make([]diagnosticFields, 0, len(configurations))
	for _, config := range configurations {
		policy := diagnosticFields{"mode": config.NetworkBindingPolicy.Mode}
		if config.NetworkBindingPolicy.InterfaceID != "" {
			policy["interfaceId"] = config.NetworkBindingPolicy.InterfaceID
			policy["localIpv4Address"] = config.NetworkBindingPolicy.LocalIPv4Address
		}
		configRows = append(configRows, diagnosticFields{
			"id": config.ConfigurationID, "displayName": config.DisplayName,
			"institutionProfileId": config.InstitutionProfileID, "institutionDisplayName": config.InstitutionDisplayName,
			"authenticationProtocolId": config.AuthenticationProtocolID, "username": config.Username,
			"credentialStored": config.CredentialStored, "storageProtection": config.StorageProtection,
			"networkBindingPolicy": policy, "autoLogin": config.AutoLogin, "autoReconnect": config.AutoReconnect,
			"runtimeAvailability": config.RuntimeAvailability, "version": optionalDiagnosticText(config.Version),
			"overrideState": optionalDiagnosticText(config.OverrideState), "overrideSchemaVersion": config.OverrideSchemaVersion,
		})
	}

	cleanup := make(map[string]bool, len(sessions.CleanupRequiredSessionIDs))
	for _, id := range sessions.CleanupRequiredSessionIDs {
		cleanup[id] = true
	}
	sessionRows := make([]diagnosticFields, 0, len(sessions.Sessions))
	for _, session := range sessions.Sessions {
		var reason, failure, binding diagnosticFields
		if source := session.StateReason; source != nil {
			reason = diagnosticFields{"code": diagnosticCode(source.Code,
				"network_binding_unavailable", "network_unavailable", "runtime_definition_unavailable",
				"protocol_run_creation_failed", "protocol_run_failed", "protocol_contract_violated",
				"automatic_reconnect_disabled", "protocol_recovery_exhausted")}
		}
		if source := session.LastAuthenticationFailure; source != nil {
			failure = diagnosticFields{
				"code": diagnosticCode(source.Code,
					"quota_exceeded", "account_suspended", "account_expired", "too_many_addresses",
					"server_session_reset", "server_session_ended", "credential_invalid", "session_in_use",
					"insufficient_funds", "account_frozen", "too_many_sessions", "authentication_rejected",
					"binding_ip_mismatch", "binding_mac_mismatch", "binding_pair_mismatch", "dhcp_required",
					"network_io_failed", "local_endpoint_in_use", "negotiation_unsupported", "incompatible_version",
					"protocol_run_creation_failed", "run_creation_failed", "runtime_definition_unavailable",
					"network_timeout", "server_busy", "protocol_response_invalid", "protocol_contract_violated", "logout_cleanup_failed"),
				"handlingRecommendation": diagnosticCode(source.HandlingRecommendation,
					"retry_after_standard_delay", "retry_after_extended_delay", "retry_after_bounded_recovery",
					"block_until_explicit_restart_or_relevant_input_change"),
			}
		}
		if source := session.SelectedNetworkBinding; source != nil {
			binding = diagnosticFields{
				"interfaceId": source.InterfaceID, "displayName": source.DisplayName, "localIpv4Address": source.LocalIPv4Address,
			}
		}
		socket := session.ProtocolSocket
		sessionRows = append(sessionRows, diagnosticFields{
			"id": session.AuthenticationSessionID, "accountName": session.AccountName,
			"displayName": session.DisplayName, "configurationId": optionalDiagnosticText(session.ConfigurationID),
			"institutionProfileId": session.InstitutionProfileID, "institutionDisplayName": session.InstitutionDisplayName,
			"authenticationProtocolId": session.AuthenticationProtocolID, "state": session.State, "intent": session.Intent,
			"revision": strconv.FormatUint(session.Revision, 10), "cleanupRequired": cleanup[session.AuthenticationSessionID],
			"updatedAt": diagnosticTimestamp(&session.UpdatedAt), "authenticationEstablishedAt": diagnosticTimestamp(session.AuthenticationEstablishedAt),
			"nextRetryAt": diagnosticTimestamp(session.NextRetryAt), "stateReason": reason,
			"selectedNetworkBinding": binding, "lastAuthenticationFailure": failure,
			"hasProtocolOverride": session.HasProtocolOverride, "hasOverrideDocument": session.HasOverrideDocument,
			"protocolSocket": diagnosticFields{
				"state": socket.State, "runGeneration": strconv.FormatUint(socket.RunGeneration, 10), "updatedAt": socket.UpdatedAt,
				"localEndpoint": diagnosticEndpoint(socket.LocalEndpoint), "remoteEndpoint": diagnosticEndpoint(socket.RemoteEndpoint),
			},
		})
	}

	interfaces := make([]diagnosticFields, 0, len(network.Interfaces))
	for _, iface := range network.Interfaces {
		assignments := make([]diagnosticFields, 0, len(iface.IPv4Assignments))
		for _, address := range iface.IPv4Assignments {
			assignments = append(assignments, diagnosticFields{
				"address": address.Address, "prefixLength": address.PrefixLength,
				"automaticCandidate": address.AutomaticCandidate, "explicitBindable": address.ExplicitBindable,
			})
		}
		interfaces = append(interfaces, diagnosticFields{
			"interfaceId": iface.InterfaceID, "displayName": iface.DisplayName, "description": iface.Description,
			"operationalState": iface.OperationalState, "physicalMedium": iface.PhysicalMedium,
			"hardwareBacked": iface.HardwareBacked, "physicalConnectorPresent": iface.PhysicalConnectorPresent,
			"filterInterface": iface.FilterInterface, "endpointInterface": iface.EndpointInterface,
			"addressAssignmentMethod": iface.AddressAssignmentMethod, "ipv4Assignments": assignments,
		})
	}

	return diagnosticFields{
		"schemaVersion": 1,
		"capturedAt":    capturedAt.UTC().Format(diagnosticTimeFormat),
		"backend": diagnosticFields{
			"productVersion": daemon.ProductVersion, "buildId": daemon.BuildID, "pid": daemon.PID,
			"desktopOwnerPid": daemon.DesktopOwnerPID, "status": daemon.Status, "mode": daemon.Mode,
			"logLevel": optionalDiagnosticText(daemon.LogLevel),
		},
		"configurations": configRows,
		"sessions":       sessionRows,
		"network": diagnosticFields{
			"available": network.Available, "revision": strconv.FormatUint(network.Revision, 10),
			"observedAt": network.ObservedAt, "interfaces": interfaces,
		},
	}
}

const diagnosticTimeFormat = "2006-01-02T15:04:05.000Z"

func diagnosticTimestamp(value *string) any {
	if value == nil {
		return nil
	}
	parsed, err := time.Parse(time.RFC3339Nano, *value)
	if err != nil {
		return nil
	}
	return parsed.UTC().Format(diagnosticTimeFormat)
}

func diagnosticCode(value string, allowed ...string) string {
	for _, code := range allowed {
		if value == code {
			return value
		}
	}
	return "other"
}

func optionalDiagnosticText(value string) any {
	if value == "" {
		return nil
	}
	return value
}

func diagnosticEndpoint(endpoint *contract.NetworkEndpoint) diagnosticFields {
	if endpoint == nil {
		return nil
	}
	return diagnosticFields{"address": endpoint.Address, "port": endpoint.Port}
}
