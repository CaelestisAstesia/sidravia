import 'dart:async';
import 'dart:math';

import 'package:flutter/foundation.dart';
import 'package:sidravia_gui/connection/state/gui_capabilities.dart';
import 'package:sidravia_gui/desktop/desktop_presence.dart';
import 'package:sidravia_gui/features/announcements/school_announcement_notifications.dart';
import 'package:sidravia_gui/features/announcements/school_announcement_policy.dart';
import 'package:sidravia_gui/features/announcements/school_announcement_window.dart';
import 'package:sidravia_gui/ipc/ipc_models.dart';
import 'package:sidravia_gui/platform/paths/product_namespace.dart';
import 'package:sidravia_gui/preferences/gui_preferences.dart';
import 'package:sidravia_gui/preferences/gui_settings.dart';

const _jluAccountAnnouncement = 'http://login.jlu.edu.cn/notice.php?id=';

/// Dispatches frontend announcement intents; daemon and preferences retain authority.
class SchoolAnnouncementController extends ChangeNotifier {
  SchoolAnnouncementController({
    required this.preferences,
    required this.desktop,
    required this.window,
    required this.notifications,
    required DateTime startedAt,
    this.namespace = '',
    DateTime Function()? clock,
  }) : _policy = SchoolAnnouncementPolicy(startedAt: startedAt),
       _clock = clock ?? DateTime.now {
    if (validateProductNamespace(namespace) == null) {
      throw const FormatException('Invalid desktop namespace');
    }
  }

  final GuiPreferences preferences;
  final DesktopPresence desktop;
  final SchoolAnnouncementWindow window;
  final SchoolAnnouncementNotifications notifications;
  final String namespace;
  final SchoolAnnouncementPolicy _policy;
  final DateTime Function() _clock;
  final Set<Future<void>> _work = {};
  GuiCapabilities? _latest;
  _Intent? _active, _personalizedWindow;
  String? _token, _feedback;
  bool _queued = false, _ready = false, _closed = false, _disposed = false;
  int _generation = 0;
  Future<void>? _starting, _closing;

  InstitutionProfile? get profile => _closed || _latest == null
      ? null
      : schoolAnnouncementProfileFor(_latest!, manual: true);
  bool get available => profile != null;
  String? get feedback => _feedback;

  Future<void> start() => _starting ??= _start();
  Future<void> _start() async {
    if (_closed) return;
    preferences.addListener(_preferencesChanged);
    desktop.addListener(_visibilityChanged);
    notifications.onClicked = _clicked;
    notifications.onFailed = _failed;
    await preferences.initialize();
    if (_closed) return;
    _ready = true;
    _observe();
  }

  void updateCapabilities(GuiCapabilities capabilities) {
    if (_closed) return;
    _latest = capabilities;
    final personalized = _personalizedWindow;
    if (capabilities.isReady &&
        personalized != null &&
        !_matches(personalized)) {
      _closePersonalizedWindow();
    }
    if (capabilities.isReady && _active != null && !_matches(_active!)) {
      _invalidate();
      _track(notifications.dismiss());
    }
    if (_ready) {
      _observe();
      _visibilityChanged();
    }
    _notify();
  }

  void _observe() {
    final capabilities = _latest;
    if (_closed || !_ready || capabilities == null) return;
    final school = _policy.consider(capabilities, preferences, _clock());
    if (_closed || school == null) return;
    final intent = _Intent(
      capabilities.configuration!,
      school,
      session: capabilities.retainedSession!,
    );
    _invalidate();
    _active = intent;
    final generation = _generation;
    _setFeedback(null);
    _track(_dispatch(intent, generation));
  }

  Future<void> _dispatch(_Intent intent, int generation) async {
    if (preferences.hiddenAnnouncementBehavior ==
        GuiHiddenAnnouncementBehavior.showImmediately) {
      await _open(intent, generation);
      return;
    }
    final visible = await desktop.refreshNotificationVisibility(
      context: _latest?.snapshot,
    );
    if (!_current(generation)) return;
    if (!_matches(intent)) return;
    if (visible == true ||
        preferences.hiddenAnnouncementBehavior ==
            GuiHiddenAnnouncementBehavior.showImmediately) {
      await _open(intent, generation);
    } else if (visible == null) {
      _setFeedback('公告暂未显示，无法确认窗口状态，可在首页查看');
      await notifications.dismiss();
    } else if (preferences.hiddenAnnouncementBehavior ==
        GuiHiddenAnnouncementBehavior.onRestore) {
      _queued = true;
      await notifications.dismiss();
      if (_current(generation)) _visibilityChanged();
    } else {
      final random = Random.secure();
      final token = List.generate(
        16,
        (_) => random.nextInt(256).toRadixString(16).padLeft(2, '0'),
      ).join();
      _token = token;
      await _send(token, generation);
    }
  }

  Future<void> _send(String token, int generation) async {
    if (preferences.notificationMode == GuiNotificationMode.silent) {
      _token = null;
      await notifications.dismiss();
      if (_current(generation)) _setFeedback('系统通知已关闭，可在首页查看公告');
      return;
    }
    final result = await notifications.show(token: token, namespace: namespace);
    if (!_current(generation) || _token != token) return;
    if (result != SchoolAnnouncementNotificationResult.submitted) {
      _token = null;
      _setFeedback(_notificationFailureMessage);
    }
  }

  bool _current(int generation) => !_closed && generation == _generation;
  bool _matches(_Intent intent) {
    final capabilities = _latest;
    if (capabilities == null) return false;
    final manual = !intent.isAutomatic;
    final current = schoolAnnouncementProfileFor(capabilities, manual: manual);
    final configuration = schoolAnnouncementConfigurationFor(
      capabilities,
      manual: manual,
    );
    return current != null &&
        configuration?.id == intent.configurationId &&
        (intent.account == null || intent.account == configuration?.username) &&
        intent.matchesSession(_latest?.retainedSession) &&
        _announcementFingerprint(current) == intent.fingerprint;
  }

  Future<SchoolAnnouncementOpenResult> openManually() async {
    if (_closed) return SchoolAnnouncementOpenResult.failed;
    final school = profile;
    final capabilities = _latest;
    _invalidate();
    final generation = _generation;
    if (school == null) {
      _setFeedback('当前学校公告暂不可用');
      _track(notifications.dismiss());
      return SchoolAnnouncementOpenResult.failed;
    }
    final intent = _Intent(
      schoolAnnouncementConfigurationFor(capabilities!, manual: true)!,
      school,
    );
    _active = intent;
    _setFeedback(null);
    final result = _open(intent, generation);
    _track(result);
    return result;
  }

  Future<SchoolAnnouncementOpenResult> _open(
    _Intent intent,
    int generation, {
    bool dismissNotification = true,
  }) async {
    if (dismissNotification) await notifications.dismiss();
    if (!_current(generation) ||
        !_matches(intent) ||
        (intent.isAutomatic &&
            preferences.announcementFrequency ==
                GuiAnnouncementFrequency.manualOnly)) {
      if (_current(generation)) _setFeedback('当前学校公告暂不可用');
      return SchoolAnnouncementOpenResult.failed;
    }
    _personalizedWindow = intent.account != null ? intent : null;
    final result = await window.open(
      intent.navigationMetadata,
      namespace: namespace,
    );
    if (_current(generation)) {
      _setFeedback(switch (result) {
        SchoolAnnouncementOpenResult.opened => null,
        SchoolAnnouncementOpenResult.unsupported => '当前环境暂不支持应用内公告',
        SchoolAnnouncementOpenResult.failed => '公告加载失败',
      });
    }
    return result;
  }

  void _clicked(String token) {
    if (_closed || _token != token) return;
    _token = null;
    final intent = _active;
    if (intent == null) {
      _setFeedback('当前学校公告暂不可用');
      return;
    }
    _track(_open(intent, _generation, dismissNotification: false));
  }

  String get _notificationFailureMessage {
    const message = '公告通知发送失败，可在首页查看';
    final code = notifications.lastFailureCode;
    return code == null ? message : '$message（错误码 $code）';
  }

  void _failed(String token) {
    if (_closed || _token != token) return;
    _token = null;
    _setFeedback(_notificationFailureMessage);
  }

  void _preferencesChanged() {
    if (_closed) return;
    if (preferences.notificationMode == GuiNotificationMode.silent &&
        _token != null) {
      ++_generation;
      _token = null;
      _track(notifications.dismiss());
    }
    if (preferences.announcementFrequency ==
        GuiAnnouncementFrequency.manualOnly) {
      if (_personalizedWindow?.isAutomatic == true) {
        _closePersonalizedWindow();
      }
      if (_active?.isAutomatic == true) {
        final hadNotification = _token != null;
        _invalidate();
        if (hadNotification) _track(notifications.dismiss());
      }
    }
    _notify();
  }

  void _visibilityChanged() {
    if (_closed ||
        !_ready ||
        !_queued ||
        desktop.isMainWindowVisible != true ||
        _latest?.isReady != true) {
      return;
    }
    _queued = false;
    final intent = _active;
    if (intent != null) {
      _track(_open(intent, _generation, dismissNotification: false));
    }
  }

  void _invalidate() {
    ++_generation;
    _active = null;
    _queued = false;
    _token = null;
  }

  void _closePersonalizedWindow() {
    _personalizedWindow = null;
    _track(window.close());
  }

  void _setFeedback(String? value) {
    if (_closed || _feedback == value) return;
    _feedback = value;
    _notify();
  }

  void _notify() {
    if (!_closed && !_disposed) notifyListeners();
  }

  void _track<T>(Future<T> future) {
    late final Future<void> guarded;
    guarded = future
        .then<void>(
          (_) {},
          onError: (Object error, StackTrace stack) {
            if (!_closed) _setFeedback('公告加载失败');
          },
        )
        .whenComplete(() => _work.remove(guarded));
    _work.add(guarded);
  }

  Future<void> close() {
    if (_closing != null) return _closing!;
    _closed = true;
    _invalidate();
    preferences.removeListener(_preferencesChanged);
    desktop.removeListener(_visibilityChanged);
    notifications.onClicked = null;
    notifications.onFailed = null;
    return _closing = _close();
  }

  Future<void> _close() async {
    await Future.wait([notifications.dispose(), window.dispose()]);
    await Future.wait(_work.toList());
    await _starting;
  }

  @override
  void dispose() {
    if (_disposed) return;
    _disposed = true;
    unawaited(close());
    super.dispose();
  }
}

String _announcementFingerprint(InstitutionProfile profile) {
  final metadata = profile.announcement!;
  return [
    profile.id,
    metadata.url,
    metadata.clientWidth,
    metadata.clientHeight,
  ].join('|');
}

class _Intent {
  _Intent(
    ConfigurationSummary configuration,
    InstitutionProfile profile, {
    SessionSummary? session,
  }) : configurationId = configuration.id,
       metadata = profile.announcement!,
       fingerprint = _announcementFingerprint(profile),
       account =
           profile.announcement!.url == _jluAccountAnnouncement &&
               configuration.username.isNotEmpty &&
               (session == null ||
                   session.accountName == configuration.username)
           ? configuration.username
           : null,
       sessionId = session?.id,
       establishedAt = session?.authenticationEstablishedAt;

  final String configurationId, fingerprint;
  final String? account;
  final String? sessionId;
  final DateTime? establishedAt;
  final AnnouncementMetadata metadata;

  bool get isAutomatic => sessionId != null;

  bool matchesSession(SessionSummary? session) =>
      sessionId == null ||
      (session?.id == sessionId &&
          session?.state == SessionState.authenticated &&
          (account == null || session?.accountName == account) &&
          session?.authenticationEstablishedAt == establishedAt);

  AnnouncementMetadata get navigationMetadata {
    final identifier = account;
    if (identifier == null) return metadata;
    return AnnouncementMetadata(
      url: '${metadata.url}${Uri.encodeComponent(identifier)}',
      clientWidth: metadata.clientWidth,
      clientHeight: metadata.clientHeight,
    );
  }
}
