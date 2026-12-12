part of 'configuration_page.dart';

extension _DesktopConfiguration on ConfigurationPageState {
  Widget _desktopConfiguration(List<Widget> content) {
    final controller = widget.controller;
    final caps = controller.capabilities;
    final colors = Theme.of(context).colorScheme;
    final items = caps.catalogReady
        ? caps.snapshot!.configurations
        : const <ConfigurationSummary>[];
    final selectedId = caps.selectedConfiguration?.id;
    final browse = widget.onBrowse!;
    final editor = Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: content,
    );
    return DesktopPage(
      title: '连接配置',
      action: FilledButton(
        onPressed: caps.canCreate && !_creating && !_saving
            ? () => browse(null)
            : null,
        child: const Text('添加配置'),
      ),
      children: [
        if (items.isEmpty)
          editor
        else
          Row(
            crossAxisAlignment: CrossAxisAlignment.start,
            children: [
              Flexible(
                flex: 1,
                child: DecoratedBox(
                  decoration: DesignEffects.groupDecoration(colors),
                  child: Padding(
                    padding: const EdgeInsets.all(7),
                    child: Column(
                      children: [
                        for (final item in items)
                          Material(
                            key: ValueKey('configuration-${item.id}'),
                            color: item.id == _boundConfigurationId
                                ? colors.primaryContainer
                                : Colors.transparent,
                            borderRadius: BorderRadius.circular(11),
                            clipBehavior: Clip.antiAlias,
                            child: ListTile(
                              selected: item.id == _boundConfigurationId,
                              contentPadding: const EdgeInsets.symmetric(
                                horizontal: 12,
                                vertical: 7,
                              ),
                              title: Text(
                                configurationLabel(item),
                                style: const TextStyle(
                                  fontWeight: FontWeight.w600,
                                  fontSize: 14,
                                ),
                                overflow: TextOverflow.ellipsis,
                              ),
                              subtitle: Tooltip(
                                message: configurationIdentity(item),
                                child: Text(
                                  [
                                    if (item.displayName !=
                                        item.institutionDisplayName)
                                      item.institutionDisplayName,
                                    if (item.displayName.isNotEmpty)
                                      item.username,
                                    if (item.version?.isNotEmpty != true)
                                      '无法核对配置版本',
                                    ?GuiCapabilities.configurationProblem(item),
                                  ].join(' · '),
                                  style: TextStyle(
                                    fontSize: 12,
                                    color: colors.onSurfaceVariant,
                                  ),
                                ),
                              ),
                              trailing: item.id == selectedId
                                  ? Icon(
                                      Icons.check_circle_outline,
                                      size: 18,
                                      color: colors.primary,
                                      semanticLabel: '已选择',
                                    )
                                  : null,
                              onTap:
                                  controller.busy ||
                                      _saving ||
                                      caps.editableTarget(item.id) == null
                                  ? null
                                  : () {
                                      if (item.id != _boundConfigurationId ||
                                          _targetChanged ||
                                          _dirty) {
                                        browse(item.id);
                                      }
                                    },
                            ),
                          ),
                      ],
                    ),
                  ),
                ),
              ),
              const SizedBox(width: 18),
              Expanded(flex: 2, child: editor),
            ],
          ),
      ],
    );
  }

  Widget _desktopActions(Widget save) {
    final controller = widget.controller;
    final caps = controller.capabilities;
    final target = _target;
    final selected =
        target != null && caps.selectedConfiguration?.id == target.id;
    return Padding(
      padding: const EdgeInsets.fromLTRB(16, 8, 16, 0),
      child: Wrap(
        alignment: _creating ? WrapAlignment.end : WrapAlignment.spaceBetween,
        spacing: 8,
        runSpacing: 6,
        crossAxisAlignment: WrapCrossAlignment.center,
        children: [
          if (!_creating)
            TextButton(
              key: const ValueKey('delete-configuration'),
              style: TextButton.styleFrom(
                foregroundColor: Theme.of(context).colorScheme.error,
              ),
              onPressed: _canDelete && !_targetChanged && !_saving && !_dirty
                  ? _confirmDelete
                  : null,
              child: const Text('删除'),
            ),
          Wrap(
            alignment: WrapAlignment.end,
            spacing: 8,
            runSpacing: 6,
            children: [
              if (target != null &&
                  !selected &&
                  target.version?.isNotEmpty == true)
                OutlinedButton(
                  onPressed:
                      caps.canSetOrdinaryAutomation &&
                          !_dirty &&
                          !_saving &&
                          !_targetChanged
                      ? () => controller.setOrdinaryAutomation(
                          target: target,
                          onInsecureStorageConfirmation: (operation) => mounted
                              ? confirmInsecureStorage(context, operation)
                              : Future.value(false),
                        )
                      : null,
                  child: const Text('选择配置'),
                ),
              save,
            ],
          ),
        ],
      ),
    );
  }
}
