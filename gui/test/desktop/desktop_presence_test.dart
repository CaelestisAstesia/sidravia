import 'dart:async';

import 'package:flutter/services.dart';
import 'package:sidravia_gui/preferences/gui_settings.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:sidravia_gui/desktop/desktop_presence.dart';

void main() {
  TestWidgetsFlutterBinding.ensureInitialized();

  Future<void> nativeCallback(MethodCall call) =>
      TestDefaultBinaryMessengerBinding.instance.defaultBinaryMessenger
          .handlePlatformMessage(
            desktopPresenceChannelName,
            const StandardMethodCodec().encodeMethodCall(call),
            (_) {},
          );

  Future<void> visibilityCallback(bool value) =>
      nativeCallback(MethodCall('visibilityChanged', value));

  test(
    'tray recovery removes the outage feedback without another alert',
    () async {
      final presence = DesktopPresence();
      addTearDown(presence.dispose);
      var failures = 0;
      var updates = 0;
      presence.onTrayUnavailable = () => failures++;
      presence.addListener(() => updates++);

      await nativeCallback(const MethodCall('trayUnavailable', true));
      expect(presence.feedback, '托盘暂不可用，请在主界面继续操作');
      expect(failures, 1);
      expect(updates, 1);
      await nativeCallback(const MethodCall('trayRecovered'));
      await nativeCallback(const MethodCall('trayRecovered'));
      expect(presence.feedback, isNull);
      expect(failures, 1);
      expect(updates, 2);
    },
  );

  test(
    'tray recovery preserves overlapping desktop command failures',
    () async {
      const channel = MethodChannel(desktopPresenceChannelName);
      final messenger =
          TestDefaultBinaryMessengerBinding.instance.defaultBinaryMessenger;
      var failPreferences = true;
      messenger.setMockMethodCallHandler(channel, (call) async {
        if (call.method == 'initialize') return 'primary';
        if (call.method == 'beginExit' ||
            (call.method == 'configurePreferences' && failPreferences)) {
          throw PlatformException(code: 'failed');
        }
        return null;
      });
      final presence = DesktopPresence(channel: channel);
      addTearDown(() {
        presence.dispose();
        messenger.setMockMethodCallHandler(channel, null);
      });
      await presence.initialize();
      Future<bool> configure() => presence.configurePreferences(
        closeBehavior: GuiCloseBehavior.hideToTray,
        startHidden: false,
      );

      expect(await configure(), isFalse);
      final preferencesFailure = presence.feedback;
      expect(preferencesFailure, contains('未能应用'));
      await nativeCallback(const MethodCall('trayUnavailable', true));
      expect(presence.feedback, preferencesFailure);
      await nativeCallback(const MethodCall('trayRecovered'));
      expect(presence.feedback, preferencesFailure);

      await nativeCallback(const MethodCall('trayUnavailable', true));
      failPreferences = false;
      expect(await configure(), isTrue);
      expect(presence.feedback, contains('托盘暂不可用'));
      expect(await presence.beginExit(), isFalse);
      final exitFailure = presence.feedback;
      expect(exitFailure, contains('无法开始退出'));
      await nativeCallback(const MethodCall('trayRecovered'));
      expect(presence.feedback, exitFailure);
      expect(await configure(), isTrue);
      expect(presence.feedback, isNull);
    },
  );

  test(
    'current query updates owner and callback including duplicate wins',
    () async {
      const channel = MethodChannel(desktopPresenceChannelName);
      final messenger =
          TestDefaultBinaryMessengerBinding.instance.defaultBinaryMessenger;
      Object? reply = true;
      messenger.setMockMethodCallHandler(
        channel,
        (call) async => call.method == 'initialize' ? 'primary' : reply,
      );
      final presence = DesktopPresence(channel: channel);
      addTearDown(() {
        presence.dispose();
        messenger.setMockMethodCallHandler(channel, null);
      });
      await presence.initialize();
      reply = false;
      expect(await presence.refreshMainWindowVisibility(), isFalse);
      expect(presence.isMainWindowVisible, isFalse);
      final pending = Completer<Object?>();
      reply = pending.future;
      final query = presence.refreshMainWindowVisibility();
      await visibilityCallback(false);
      pending.complete(true);
      expect(await query, isFalse);
      expect(presence.isMainWindowVisible, isFalse);
      expect(presence.enabled, isTrue);
    },
  );
  test(
    'invalid queries preserve availability and unrelated feedback',
    () async {
      const channel = MethodChannel(desktopPresenceChannelName);
      final messenger =
          TestDefaultBinaryMessengerBinding.instance.defaultBinaryMessenger;
      Object? reply = true;
      messenger.setMockMethodCallHandler(channel, (call) async {
        if (call.method == 'initialize') return 'primary';
        if (call.method == 'configurePreferences') {
          throw PlatformException(code: 'failed');
        }
        if (reply is Exception) throw reply;
        return reply;
      });
      final presence = DesktopPresence(channel: channel);
      addTearDown(() {
        presence.dispose();
        messenger.setMockMethodCallHandler(channel, null);
      });
      await presence.initialize();
      await presence.configurePreferences(
        closeBehavior: GuiCloseBehavior.exit,
        startHidden: false,
      );
      final feedback = presence.feedback;
      for (final value in ['false', PlatformException(code: 'failed')]) {
        reply = value;
        expect(await presence.refreshMainWindowVisibility(), isNull);
        expect(presence.enabled, isTrue);
        expect(presence.feedback, feedback);
        expect(presence.isMainWindowVisible, isTrue);
      }
      reply = null; // A valid native unknown clears the previous observation.
      expect(await presence.refreshMainWindowVisibility(), isNull);
      expect(presence.isMainWindowVisible, isNull);
      expect(presence.feedback, feedback);
      final pending = Completer<Object?>();
      reply = pending.future;
      final query = presence.refreshMainWindowVisibility();
      await visibilityCallback(false);
      pending.completeError(PlatformException(code: 'failed'));
      expect(await query, isFalse);
      expect(presence.feedback, feedback);
    },
  );
  test(
    'visibility query timeout and disposed query do not guess cached state',
    () async {
      const channel = MethodChannel(desktopPresenceChannelName);
      final messenger =
          TestDefaultBinaryMessengerBinding.instance.defaultBinaryMessenger;
      Object? reply = true;
      messenger.setMockMethodCallHandler(
        channel,
        (call) async => call.method == 'initialize' ? 'primary' : reply,
      );
      final presence = DesktopPresence(channel: channel);
      addTearDown(() => messenger.setMockMethodCallHandler(channel, null));
      var disposed = false;
      try {
        await presence.initialize();
        final pending = Completer<Object?>();
        reply = pending.future;
        expect(await presence.refreshMainWindowVisibility(), isNull);
        expect(presence.enabled, isTrue);
        pending.complete(false);
        await Future<void>.delayed(Duration.zero);
        expect(presence.isMainWindowVisible, isTrue);
        final late = Completer<Object?>();
        reply = late.future;
        final query = presence.refreshMainWindowVisibility();
        presence.dispose();
        disposed = true;
        late.complete(false);
        expect(await query, isNull);
        expect(
          await DesktopPresence.disabled().refreshMainWindowVisibility(),
          isNull,
        );
      } finally {
        if (!disposed) presence.dispose();
      }
    },
  );
  test(
    'newer query supersedes old reply without changing callback authority',
    () async {
      const channel = MethodChannel(desktopPresenceChannelName);
      final messenger =
          TestDefaultBinaryMessengerBinding.instance.defaultBinaryMessenger;
      Object? reply = true;
      messenger.setMockMethodCallHandler(
        channel,
        (call) async => call.method == 'initialize' ? 'primary' : reply,
      );
      final presence = DesktopPresence(channel: channel);
      addTearDown(() {
        presence.dispose();
        messenger.setMockMethodCallHandler(channel, null);
      });
      await presence.initialize();
      final old = Completer<Object?>();
      reply = old.future;
      final first = presence.refreshMainWindowVisibility();
      await Future<void>.delayed(Duration.zero);
      reply = false;
      expect(await presence.refreshMainWindowVisibility(), isFalse);
      old.complete(true);
      expect(await first, isNull);
      expect(presence.isMainWindowVisible, isFalse);
    },
  );

  test(
    'initialize reports activatedExisting and primary from native',
    () async {
      const channel = MethodChannel(desktopPresenceChannelName);
      final messenger =
          TestDefaultBinaryMessengerBinding.instance.defaultBinaryMessenger;
      addTearDown(() => messenger.setMockMethodCallHandler(channel, null));

      messenger.setMockMethodCallHandler(channel, (call) async {
        expect(call.method, 'initialize');
        expect(call.arguments, '');
        return 'activatedExisting';
      });
      final presence = DesktopPresence(channel: channel);
      addTearDown(presence.dispose);

      expect(
        await presence.initialize(),
        DesktopPresenceDisposition.activatedExisting,
      );

      messenger.setMockMethodCallHandler(channel, (call) async => 'primary');
      expect(await presence.initialize(), DesktopPresenceDisposition.primary);
    },
  );

  test(
    'desktop preference map, begin and cancel use existing channel',
    () async {
      const channel = MethodChannel(desktopPresenceChannelName);
      final messenger =
          TestDefaultBinaryMessengerBinding.instance.defaultBinaryMessenger;
      final calls = <MethodCall>[];
      messenger.setMockMethodCallHandler(channel, (call) async {
        calls.add(call);
        return call.method == 'initialize' ? 'primary' : null;
      });
      addTearDown(() => messenger.setMockMethodCallHandler(channel, null));
      final presence = DesktopPresence(channel: channel);
      addTearDown(presence.dispose);
      expect(presence.enabled, false);
      await presence.initialize();
      expect(presence.enabled, true);
      await nativeCallback(const MethodCall('trayUnavailable'));
      expect(presence.feedback, contains('托盘暂不可用'));
      expect(
        await presence.configurePreferences(
          closeBehavior: GuiCloseBehavior.exit,
          startHidden: true,
        ),
        true,
      );
      expect(presence.feedback, isNull);
      expect(calls.last.arguments, {'closeToTray': false, 'startHidden': true});
      expect(await presence.beginExit(), true);
      await presence.cancelExit();
      expect(calls.map((c) => c.method), [
        'initialize',
        'getVisibility',
        'configurePreferences',
        'beginExit',
        'cancelExit',
      ]);
      messenger.setMockMethodCallHandler(
        channel,
        (_) async => throw PlatformException(code: 'failed'),
      );
      expect(
        await presence.configurePreferences(
          closeBehavior: GuiCloseBehavior.hideToTray,
          startHidden: false,
        ),
        false,
      );
      expect(presence.feedback, contains('未能应用'));
      expect(presence.feedback, isNot(contains('已保存')));
      expect(await presence.beginExit(), false);
    },
  );

  test('initialize passes the exact namespace argument', () async {
    const channel = MethodChannel(desktopPresenceChannelName);
    final messenger =
        TestDefaultBinaryMessengerBinding.instance.defaultBinaryMessenger;
    addTearDown(() => messenger.setMockMethodCallHandler(channel, null));
    messenger.setMockMethodCallHandler(channel, (call) async {
      expect(call.method, 'initialize');
      expect(call.arguments, 'Ns02-Native-A');
      return 'primary';
    });
    final presence = DesktopPresence(
      channel: channel,
      namespace: 'Ns02-Native-A',
    );
    addTearDown(presence.dispose);
    expect(await presence.initialize(), DesktopPresenceDisposition.primary);
  });

  test(
    'native initialization failure never blocks the primary bootstrap',
    () async {
      const channel = MethodChannel(desktopPresenceChannelName);
      final messenger =
          TestDefaultBinaryMessengerBinding.instance.defaultBinaryMessenger;
      addTearDown(() => messenger.setMockMethodCallHandler(channel, null));
      messenger.setMockMethodCallHandler(channel, (call) async {
        throw StateError('missing native');
      });

      final presence = DesktopPresence(channel: channel);
      addTearDown(presence.dispose);
      expect(await presence.initialize(), DesktopPresenceDisposition.primary);
    },
  );

  test('DesktopPresence.destroy asks native to destroy once', () async {
    const channel = MethodChannel(desktopPresenceChannelName);
    final messenger =
        TestDefaultBinaryMessengerBinding.instance.defaultBinaryMessenger;
    final methods = <String>[];
    addTearDown(() => messenger.setMockMethodCallHandler(channel, null));
    messenger.setMockMethodCallHandler(channel, (call) async {
      methods.add(call.method);
      return null;
    });

    final presence = DesktopPresence(channel: channel);
    addTearDown(presence.dispose);
    await presence.destroy();

    expect(methods, ['destroy']);
  });

  test('disabled presence never touches the channel', () async {
    final presence = DesktopPresence.disabled();
    expect(presence.enabled, isFalse);
    expect(await presence.initialize(), DesktopPresenceDisposition.primary);
    await presence.destroy();
  });
}
