import 'dart:convert';

import 'package:sidravia_gui/connection/gui_controller.dart';
import 'package:sidravia_gui/ipc/ipc_models.dart';

// Keep the backend projection in sync with diagnostic_snapshot.go. Only named
// public fields enter the artifact. A null section means no observation.
String? _timestamp(DateTime? value) => value == null
    ? null
    : DateTime.fromMillisecondsSinceEpoch(
        value.millisecondsSinceEpoch,
        isUtc: true,
      ).toIso8601String();

String _diagnosticCode(String value, Set<String> allowed) =>
    allowed.contains(value) ? value : 'other';

String captureRuntimeSnapshot(
  GuiController controller, {
  DateTime? capturedAt,
}) {
  final snapshot = controller.snapshot;
  final daemon = snapshot?.daemon;
  final network = snapshot?.network;
  final business = controller.business.snapshot;
  final statistics = business?.statistics;
  final linked = controller.state == GuiConnectionState.ready;
  Object? endpoint(NetworkEndpoint? e) =>
      e == null ? null : {'address': e.address, 'port': e.port};
  return const JsonEncoder.withIndent('  ').convert({
    'schemaVersion': 1,
    'capturedAt': _timestamp(capturedAt ?? controller.presentationClock.now),
    'frontend': {
      'connectionState': controller.state.name,
      'busy': controller.busy,
      'snapshotState': snapshot == null
          ? 'unavailable'
          : linked
          ? 'current'
          : 'last_observed',
      // The account view queries only its selected session. Read its existing
      // observation without starting a diagnostics query or exposing messages.
      'businessObservation': business == null
          ? null
          : {
              'sessionId': business.sessionId,
              'runGeneration': business.runGeneration.toString(),
              'revision': business.revision.toString(),
              'current':
                  linked && business.current && !controller.business.stale,
              'statisticsSupported': business.statisticsSupported,
              'textSupported': business.textSupported,
              'updatedAt': _timestamp(business.updatedAt),
              'statistics': statistics == null
                  ? null
                  : {
                      'receivedAt': _timestamp(statistics.receivedAt),
                      'trafficBytes': statistics.trafficBytes,
                      'balanceCents': statistics.balanceCents,
                    },
              'messageCount': business.messages.length,
              'lastMessageReceivedAt': business.messages.isEmpty
                  ? null
                  : _timestamp(business.messages.last.receivedAt),
            },
    },
    'backend': daemon == null
        ? null
        : {
            'productVersion': daemon.productVersion,
            'buildId': daemon.buildId,
            'pid': daemon.pid,
            'desktopOwnerPid': daemon.desktopOwnerPid,
            'status': daemon.status,
            'mode': daemon.mode,
            'logLevel': daemon.logLevel,
          },
    'configurations': snapshot?.configurations
        .map(
          (c) => {
            'id': c.id,
            'displayName': c.displayName,
            'institutionProfileId': c.institutionProfileId,
            'institutionDisplayName': c.institutionDisplayName,
            'authenticationProtocolId': c.authenticationProtocolId,
            'username': c.username,
            'credentialStored': c.credentialStored,
            'storageProtection': c.storageProtection,
            'networkBindingPolicy': c.networkBindingPolicy.toJson(),
            'autoLogin': c.autoLogin,
            'autoReconnect': c.autoReconnect,
            'runtimeAvailability': c.runtimeAvailability.wireValue,
            'version': c.version,
            'overrideState': c.overrideState,
            'overrideSchemaVersion': c.overrideSchemaVersion,
          },
        )
        .toList(),
    'sessions': snapshot?.sessions
        .map(
          (s) => {
            'id': s.id,
            'accountName': s.accountName,
            'displayName': s.displayName,
            'configurationId': s.configurationId,
            'institutionProfileId': s.institutionProfileId,
            'institutionDisplayName': s.institutionDisplayName,
            'authenticationProtocolId': s.authenticationProtocolId,
            'state': s.state.wireValue,
            'intent': s.intent.wireValue,
            'revision': s.revision.toString(),
            'cleanupRequired': s.cleanupRequired,
            'updatedAt': _timestamp(s.updatedAt),
            'authenticationEstablishedAt': _timestamp(
              s.authenticationEstablishedAt,
            ),
            'nextRetryAt': _timestamp(s.nextRetryAt),
            'stateReason': s.stateReason == null
                ? null
                : {
                    'code': _diagnosticCode(s.stateReason!.code, const {
                      'network_binding_unavailable',
                      'network_unavailable',
                      'runtime_definition_unavailable',
                      'protocol_run_creation_failed',
                      'protocol_run_failed',
                      'protocol_contract_violated',
                      'automatic_reconnect_disabled',
                      'protocol_recovery_exhausted',
                    }),
                  },
            'selectedNetworkBinding': s.selectedNetworkBinding == null
                ? null
                : {
                    'interfaceId': s.selectedNetworkBinding!.interfaceId,
                    'displayName': s.selectedNetworkBinding!.displayName,
                    'localIpv4Address':
                        s.selectedNetworkBinding!.localIpv4Address,
                  },
            'lastAuthenticationFailure': s.lastAuthenticationFailure == null
                ? null
                : {
                    'code': _diagnosticCode(
                      s.lastAuthenticationFailure!.code,
                      const {
                        'quota_exceeded',
                        'account_suspended',
                        'account_expired',
                        'too_many_addresses',
                        'server_session_reset',
                        'server_session_ended',
                        'credential_invalid',
                        'session_in_use',
                        'insufficient_funds',
                        'account_frozen',
                        'too_many_sessions',
                        'authentication_rejected',
                        'binding_ip_mismatch',
                        'binding_mac_mismatch',
                        'binding_pair_mismatch',
                        'dhcp_required',
                        'network_io_failed',
                        'local_endpoint_in_use',
                        'negotiation_unsupported',
                        'incompatible_version',
                        'protocol_run_creation_failed',
                        'run_creation_failed',
                        'runtime_definition_unavailable',
                        'network_timeout',
                        'server_busy',
                        'protocol_response_invalid',
                        'protocol_contract_violated',
                        'logout_cleanup_failed',
                      },
                    ),
                    'handlingRecommendation': _diagnosticCode(
                      s.lastAuthenticationFailure!.handlingRecommendation,
                      const {
                        'retry_after_standard_delay',
                        'retry_after_extended_delay',
                        'retry_after_bounded_recovery',
                        'block_until_explicit_restart_or_relevant_input_change',
                      },
                    ),
                  },
            'hasProtocolOverride': s.hasProtocolOverride,
            'hasOverrideDocument': s.hasOverrideDocument,
            'protocolSocket': {
              'state': s.protocolSocket.state,
              'runGeneration': s.protocolSocket.runGeneration.toString(),
              'updatedAt': s.protocolSocket.updatedAt,
              'localEndpoint': endpoint(s.protocolSocket.localEndpoint),
              'remoteEndpoint': endpoint(s.protocolSocket.remoteEndpoint),
            },
          },
        )
        .toList(),
    'network': network == null
        ? null
        : {
            'available': network.available,
            'revision': network.revision.toString(),
            'observedAt': network.observedAt,
            'interfaces': network.interfaces
                .map(
                  (i) => {
                    'interfaceId': i.interfaceId,
                    'displayName': i.displayName,
                    'description': i.description,
                    'operationalState': i.operationalState,
                    'physicalMedium': i.physicalMedium,
                    'hardwareBacked': i.hardwareBacked,
                    'physicalConnectorPresent': i.physicalConnectorPresent,
                    'filterInterface': i.filterInterface,
                    'endpointInterface': i.endpointInterface,
                    'addressAssignmentMethod': i.addressAssignmentMethod,
                    'ipv4Assignments': i.ipv4Assignments
                        .map(
                          (a) => {
                            'address': a.address,
                            'prefixLength': a.prefixLength,
                            'automaticCandidate': a.automaticCandidate,
                            'explicitBindable': a.explicitBindable,
                          },
                        )
                        .toList(),
                  },
                )
                .toList(),
          },
  });
}
