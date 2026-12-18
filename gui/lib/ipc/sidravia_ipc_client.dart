import 'package:sidravia_gui/ipc/business_models.dart';
export 'package:sidravia_gui/ipc/business_models.dart';
import 'package:sidravia_gui/ipc/ipc_models.dart';
import 'package:sidravia_gui/ipc/state_subscription.dart';

abstract interface class SidraviaIpcClient {
  Future<DaemonStatus> daemonStatus();
  Future<List<InstitutionProfile>> profileList();
  Future<List<ConfigurationSummary>> configurationList();
  Future<List<SessionSummary>> sessionList();
  Future<ConfigurationSummary> configurationCreate({
    required NetworkBindingPolicy networkBindingPolicy,
    required String institutionProfileId,
    required String username,
    required String password,
    required bool autoLogin,
    required bool autoReconnect,
    required bool allowInsecureStorage,
  });
  Future<ConfigurationSummary> configurationUpdate({
    required String configurationId,
    required String institutionProfileId,
    required String username,
    String? password,
    NetworkBindingPolicy? networkBindingPolicy,
    bool allowInsecureStorage = false,
  });
  Future<ConfigurationSummary> configurationSetPassword({
    required String configurationId,
    required String password,
    bool allowInsecureStorage = false,
  });
  Future<SessionSummary> sessionStartConfiguration(String configurationId);
  Future<SessionSummary> sessionStop(String sessionId);
  Future<SessionRemoveResult> sessionRemove(String sessionId);
  Future<SessionSummary> sessionEnsureRunning(String sessionId);
  Future<SessionSummary> sessionRestart(String sessionId);
  Future<ConfigurationSummary> configurationSetAutoLogin({
    required String configurationId,
    required bool autoLogin,
    bool allowInsecureStorage = false,
  });
  Future<ConfigurationSummary> configurationSetAutoReconnect({
    required String configurationId,
    required bool autoReconnect,
    bool allowInsecureStorage = false,
  });
  Future<ConfigurationRemoveResult> configurationRemove(
    String configurationId, {
    required String expectedVersion,
    bool allowInsecureStorage = false,
  });
  Future<void> close();
}

/// The already-existing typed `daemon.stop` capability. Keeping this separate
/// lets development previews implement only the shared read/write surface
/// without ever exposing a stop path.
abstract interface class SidraviaDesktopClient implements SidraviaIpcClient {
  Future<DaemonStopResult> daemonStop();
}

/// Optional discovery; preview clients and the shared UI surface stay unchanged.
abstract interface class SidraviaIssuesClient {
  Future<DaemonIssues?> daemonIssues();
}

abstract interface class SidraviaOrdinaryAutomationClient {
  Future<OrdinaryAutomation?> ordinaryAutomation();
  Future<OrdinaryAutomation> updateOrdinaryAutomation({
    ConfigurationSummary? target,
    bool? autoLogin,
    bool? autoReconnect,
    bool allowInsecureStorage = false,
  });
}

abstract interface class SidraviaNetworkClient {
  Future<NetworkInterfacesSnapshot> networkInterfaces();
  Future<ConfigurationSummary> configurationSetNetworkBindingPolicy({
    required String configurationId,
    required NetworkBindingPolicy policy,
    bool allowInsecureStorage = false,
  });
}

/// Optional curated artifact export. Base client implementers need not expose it.
abstract interface class SidraviaDiagnosticClient {
  Future<DiagnosticExport> diagnosticsExport();
}

/// Optional owned live state; existing previews need only the base interface.
abstract interface class SidraviaStateClient {
  Future<StateSubscription> subscribeStateEvents();
}

/// Application-owned reversible preparation; previews omit this capability.
abstract interface class SidraviaMaintenanceClient {
  Future<MaintenanceStatus> updateStatus();
  Future<MaintenanceStatus> updateAcknowledge(
    String operationId,
    bool accepted,
    bool visible,
  );
}

/// An owned read-only request; cancellation never closes the authentication client.
abstract interface class BusinessQuery {
  Future<BusinessSnapshot> get result;
  Future<void> cancel();
}

abstract interface class SidraviaBusinessClient {
  BusinessQuery queryBusiness(String sessionId);
}

/// Configuration editing supported by the matching desktop daemon.
abstract interface class SidraviaOverrideClient {
  Future<ConfigurationOverride> configurationOverride(
    String id, {
    String? expectedDocument,
  });
  Future<OverrideValidation> validateOverride(String profile, String document);
  Future<ConfigurationSummary> saveConfigurationEdit(
    Map<String, Object?> fields, {
    required bool creating,
    required bool allowInsecureStorage,
  });
  Future<SessionSummary> startConfigurationVersion(String id, String version);
}
