import 'package:flutter/material.dart';
import 'package:flutter/services.dart';

import '../../platform/paths/file_locations.dart';

Future<void> showFileLocations(BuildContext context) {
  final locations = readLocations();
  return showDialog<void>(
    context: context,
    builder: (context) => FileLocationsDialog(locations: locations),
  );
}

class FileLocationsDialog extends StatelessWidget {
  const FileLocationsDialog({super.key, required this.locations});
  final Future<List<FileLocation>> locations;

  Future<void> _act(BuildContext context, FileLocation item, bool copy) async {
    String message;
    try {
      if (copy) {
        await Clipboard.setData(ClipboardData(text: item.path));
        message = '路径已复制';
      } else {
        await openLocation(item.key);
        return;
      }
    } on Object {
      message = copy ? '无法复制路径' : '无法打开目录，请确认目录已存在且可访问';
    }
    if (context.mounted) {
      final messenger = ScaffoldMessenger.of(context);
      messenger.hideCurrentSnackBar();
      messenger.showSnackBar(SnackBar(content: Text(message)));
    }
  }

  @override
  Widget build(BuildContext context) => AlertDialog(
    title: const Text('文件位置'),
    scrollable: true,
    content: SizedBox(
      width: 520,
      child: FutureBuilder<List<FileLocation>>(
        future: locations,
        builder: (context, snapshot) {
          if (snapshot.hasError || snapshot.data?.isEmpty == true) {
            return const Text('无法获取文件位置，请检查安装是否完整。');
          }
          if (!snapshot.hasData) return const LinearProgressIndicator();
          return Column(
            crossAxisAlignment: CrossAxisAlignment.stretch,
            children: [
              for (final item in snapshot.requireData) ...[
                Row(
                  children: [
                    Expanded(
                      child: Text(
                        locationTitles[item.key]!,
                        style: Theme.of(context).textTheme.titleSmall,
                      ),
                    ),
                    IconButton(
                      tooltip: '复制路径',
                      icon: const Icon(Icons.copy_outlined),
                      onPressed: () => _act(context, item, true),
                    ),
                    if (!item.protected)
                      IconButton(
                        tooltip: '打开所在目录',
                        icon: const Icon(Icons.folder_open_outlined),
                        onPressed: () => _act(context, item, false),
                      ),
                  ],
                ),
                SelectableText(
                  item.path,
                  style: Theme.of(context).textTheme.bodySmall,
                ),
                if (item.protected) const Text('服务账户专用目录'),
                if (item != snapshot.requireData.last) const Divider(),
              ],
            ],
          );
        },
      ),
    ),
    actions: [
      TextButton(
        onPressed: () => Navigator.pop(context),
        child: const Text('关闭'),
      ),
    ],
  );
}
