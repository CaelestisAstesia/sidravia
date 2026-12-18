import 'dart:convert';

import 'file_locations_stub.dart'
    if (dart.library.io) 'file_locations_io.dart'
    as host;

const locationTitles = {
  'configurations': '连接配置',
  'preferences': '应用偏好',
  'runtime': '运行目录',
  'logs': '日志目录',
  'updates': '更新缓存',
  'installation': '安装目录',
  'profiles': '机构配置',
  'maintenance': '安装维护',
  'previous-configurations': '旧版连接配置',
  'previous-preferences': '旧版应用偏好',
};
typedef FileLocation = ({String key, String path, bool protected});
Future<List<FileLocation>> readLocations() async {
  final items =
      jsonDecode(await host.queryLocations(['paths', '--json'])) as List;
  return [
    for (final item in items.cast<Map<String, dynamic>>())
      if (locationTitles.containsKey(item['key']))
        (
          key: item['key'] as String,
          path: item['path'] as String,
          protected: item['protected'] as bool,
        ),
  ];
}

Future<void> openLocation(String key) async {
  if (!locationTitles.containsKey(key)) throw const FormatException();
  await host.queryLocations(['gui', 'open-location', key]);
}

bool get supportsFileLocations => host.supported;
