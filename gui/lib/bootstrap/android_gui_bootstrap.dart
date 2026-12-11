import 'package:flutter/services.dart';

import 'gui_bootstrap.dart';

class AndroidGuiBootstrap implements GuiBootstrapper, GuiHeadlessBootstrapper {
  const AndroidGuiBootstrap();

  static const _channel = MethodChannel('sidravia/android_core');

  @override
  Future<GuiBootstrapResult> connectHeadlessBackend() => bootstrap();

  @override
  Future<GuiBootstrapResult> bootstrap() async {
    try {
      final response = await _channel.invokeMethod<String>('bootstrap');
      if (response != null) return decodeGuiBootstrap(response);
      return const GuiBootstrapResult.failure(GuiBootstrapFailure.failed);
    } on PlatformException catch (error) {
      return GuiBootstrapResult.failure(
        guiBootstrapFailures[error.code] ?? GuiBootstrapFailure.failed,
      );
    } on MissingPluginException {
      return const GuiBootstrapResult.failure(
        GuiBootstrapFailure.unsupportedPlatform,
      );
    }
  }
}
