part of 'ipc_models.dart';

class OrdinaryAutomation {
  const OrdinaryAutomation({
    required this.selectedConfigurationId,
    required this.autoLogin,
    required this.autoReconnect,
  });

  final String? selectedConfigurationId;
  final bool autoLogin, autoReconnect;
}

OrdinaryAutomation decodeOrdinaryAutomation(String source) {
  final value = decodeObject(source, const {
    'selectedConfigurationId',
    'autoLogin',
    'autoReconnect',
  });
  final id = value['selectedConfigurationId'];
  final login = value['autoLogin'];
  final reconnect = value['autoReconnect'];
  if (id is! String || login is! bool || reconnect is! bool) {
    throw const IpcProtocolException();
  }
  return OrdinaryAutomation(
    selectedConfigurationId: id.isEmpty ? null : id,
    autoLogin: login,
    autoReconnect: reconnect,
  );
}
