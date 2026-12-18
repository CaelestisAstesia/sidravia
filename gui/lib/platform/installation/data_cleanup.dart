import '../integration_failure.dart';

class DataCleanupPreview {
  const DataCleanupPreview(this.confirmation, this.categories, this.retained);

  final String confirmation;
  final List<String> categories;
  final List<String> retained;

  static DataCleanupPreview? decode(Map<String, dynamic> response) {
    requireCleanupSuccess(response);
    if (response['supported'] != true) return null;
    final confirmation = response['confirmation'];
    final categories = response['categories'] ?? const [];
    final retained = response['retained'] ?? const [];
    if (confirmation is! String ||
        !RegExp(r'^[0-9a-f]{64}$').hasMatch(confirmation) ||
        categories is! List ||
        !categories.every((value) => value is String) ||
        retained is! List ||
        !retained.every((value) => value is String)) {
      throw const IntegrationFailure('维护工具返回了无效的清理预览。');
    }
    return DataCleanupPreview(
      confirmation,
      categories.cast<String>(),
      retained.cast<String>(),
    );
  }
}

abstract interface class DataCleanupManager {
  Future<DataCleanupPreview?> previewCleanup();
  Future<void> applyCleanup(String confirmation);
}

void requireCleanupSuccess(Map<String, dynamic> response) {
  if (response['ok'] == true) return;
  throw IntegrationFailure(switch (response['code']) {
    'cleanup_busy' => '后台正在运行或安装正在维护。请停止后台或等待维护结束后重试。',
    'cleanup_preview_expired' || 'cleanup_scope_changed' => '清理范围已变化，请重新确认。',
    'cleanup_credentials_pending' => '凭据仍待清理。请解锁系统密钥环后重试。',
    'cleanup_files_pending' => '部分文件仍待清理。请关闭其他 Sidravia 窗口后重试。',
    'cleanup_catalog_unavailable' => '无法读取配置文件，待清理的数据已保留。',
    _ => '无法完成本机数据清理。',
  });
}
