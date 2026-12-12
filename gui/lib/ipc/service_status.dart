import 'package:sidravia_gui/bootstrap/gui_bootstrap.dart';
import 'package:sidravia_gui/ipc/ipc_models.dart';
import 'package:sidravia_gui/ipc/sidravia_ipc_client.dart';

/// The relay has already matched the generation. Confirm the application
/// identity on this connection before reporting any status to the UI.
Future<DaemonStatus> readServiceStatus(
  SidraviaIpcClient client,
  WindowsServiceBootstrap bootstrap,
) async {
  final status = await client.daemonStatus();
  if (status.pid != bootstrap.daemonPid ||
      status.productVersion != bootstrap.productVersion ||
      status.buildId != bootstrap.buildId ||
      status.status != 'running' ||
      status.mode != 'windows_service' ||
      status.desktopOwnerPid != null ||
      status.sessionMode != DaemonSessionMode.single) {
    throw const IpcTransportException('ipc_handshake_failed');
  }
  return status;
}
