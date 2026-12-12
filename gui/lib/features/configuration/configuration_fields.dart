part of 'configuration_page.dart';

extension _ConfigurationFields on ConfigurationPageState {
  Widget _configurationFields(
    List<InstitutionProfile> profiles,
    void Function(VoidCallback) update, {
    Widget? footer,
  }) {
    final success = Theme.of(context).brightness == Brightness.dark
        ? AppColors.successDark
        : AppColors.success;
    return DesignGroup.form(
      key: const ValueKey('configuration-fields'),
      children: [
        if (footer != null)
          Padding(
            padding: const EdgeInsets.fromLTRB(16, 8, 16, 14),
            child: Row(
              children: [
                Expanded(
                  child: Text(
                    _creating ? '添加配置' : '编辑配置',
                    style: const TextStyle(
                      fontSize: 15,
                      fontWeight: FontWeight.w600,
                    ),
                  ),
                ),
                if (!_creating &&
                    widget.controller.capabilities.selectedConfiguration?.id ==
                        _boundConfigurationId)
                  Container(
                    decoration: ShapeDecoration(
                      shape: const StadiumBorder(),
                      color: success.withValues(alpha: .11),
                    ),
                    padding: const EdgeInsets.symmetric(
                      horizontal: 10,
                      vertical: 4,
                    ),
                    child: Row(
                      mainAxisSize: MainAxisSize.min,
                      children: [
                        Icon(
                          Icons.check_circle_outline,
                          size: 14,
                          color: success,
                        ),
                        const SizedBox(width: 6),
                        Text(
                          '已选择',
                          style: TextStyle(
                            color: success,
                            fontSize: 12,
                            height: 1.4,
                          ),
                        ),
                      ],
                    ),
                  ),
              ],
            ),
          ),
        DesignChoiceRow<String>(
          title: '机构',
          value: _profile ?? '',
          options: [
            for (final p in profiles) DesignChoiceOption(p.id, p.displayName),
          ],
          onChanged: _saving || widget.controller.busy || !_canSave
              ? null
              : _changeProfile,
        ),
        DesignInputRow(
          label: '账号',
          controller: _username,
          enabled: !_saving && !widget.controller.busy && _canSave,
          hint: '输入账号',
          error: _usernameError,
        ),
        if (widget.fromCatalog && _supportsPasswordStorage)
          DesignInputRow(
            label: '配置名称',
            controller: _displayName,
            enabled: !_saving && !widget.controller.busy && _canSave,
            hint: '选填',
          ),
        ConfigurationPasswordRow(
          controller: _password,
          enabled: !_saving && !widget.controller.busy && _canSave,
          credentialStored: _credentialStored,
          error: _passwordError,
          savedStorage: _savedPasswordStorage,
          storage: _passwordStorage,
          onStorageChanged: _supportsPasswordStorage
              ? (value) => update(() => _passwordStorage = value)
              : null,
          onCancel: () => update(() {
            _passwordError = null;
            _passwordStorage = ConfigurationPasswordStorage.keyring;
          }),
        ),
        NetworkBindingSection(
          controller: widget.controller,
          policy: _binding,
          onChanged: _saving || widget.controller.busy || !_canSave
              ? null
              : (value) => update(() => _binding = value),
        ),
        ?footer,
      ],
    );
  }
}
