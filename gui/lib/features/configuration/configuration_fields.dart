part of 'configuration_page.dart';

extension _ConfigurationFields on ConfigurationPageState {
  Widget _configurationFields(
    List<InstitutionProfile> profiles,
    void Function(VoidCallback) update,
  ) => DesignGroup(
    key: const ValueKey('configuration-fields'),
    children: [
      DesignChoiceRow<String>(
        title: '机构',
        value: _profile ?? '',
        options: [for (final p in profiles) (p.id, p.displayName)],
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
    ],
  );
}
