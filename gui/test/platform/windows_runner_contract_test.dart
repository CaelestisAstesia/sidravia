import 'dart:io';

import 'package:flutter_test/flutter_test.dart';

void main() {
  test('school webpage carrier channel shares runner ownership', () {
    final runner = File('windows/runner/flutter_window.cpp').readAsStringSync();
    final header = File('windows/runner/flutter_window.h').readAsStringSync();
    final cmake = File('windows/runner/CMakeLists.txt').readAsStringSync();
    final content = File('windows/runner/flutter_content_channels.cpp')
        .readAsStringSync();
    expect(content, contains('"sidravia/announcements"'));
    expect(
      content,
      contains('school_announcement_window_->Open(GetHandle(), *arguments)'),
    );
    expect(header, contains('std::unique_ptr<SchoolAnnouncementWindow>'));
    final destruction = runner.split('void FlutterWindow::OnDestroy()').last;
    expect(
      destruction.indexOf('school_announcement_window_.reset()'),
      lessThan(destruction.indexOf('flutter_controller_ = nullptr')),
    );
    expect(cmake, contains('"announcement_window.cpp"'));
    expect(cmake, contains('FetchContent_MakeAvailable(sidravia_webview2)'));
    expect(cmake, contains('WebView2LoaderStatic.lib'));
  });

  test('Windows runner owns a DPI-aware custom resizable frame', () {
    final runner = File('windows/runner/win32_window.cpp').readAsStringSync();
    final main = File('windows/runner/main.cpp').readAsStringSync();
    final flutterWindow = File('windows/runner/flutter_window.cpp')
        .readAsStringSync();

    expect(runner, contains('WS_OVERLAPPEDWINDOW'));
    expect(runner, isNot(contains('WS_POPUP')));
    expect(runner, contains('WM_NCCALCSIZE'));
    expect(runner, contains('Entire outer rectangle becomes client space'));
    expect(runner, contains('monitor_info.rcWork'));
    expect(runner, contains('sidravia_frame::PhysicalMinimum'));
    expect(runner, contains('SetWindowSubclass(content, ChildFrameProc'));
    expect(runner, contains('return HTTRANSPARENT'));
    expect(runner, contains('VK_F4'));
    expect(runner, contains('SC_CLOSE'));
    expect(runner, contains('DWMWA_WINDOW_CORNER_PREFERENCE'));
    expect(runner, contains('DwmExtendFrameIntoClientArea'));
    expect(runner, isNot(contains('CreateRoundRectRgn')));
    expect(runner, contains('WM_NCHITTEST'));
    expect(runner, contains('WM_GETMINMAXINFO'));
    expect(flutterWindow, contains('configureFrame'));
    expect(flutterWindow, contains('setModalBlocked'));
    expect(flutterWindow, contains('HTMAXBUTTON'));
    expect(flutterWindow, contains('DwmDefWindowProc'));
    expect(
      flutterWindow.indexOf('// Frame messages must precede'),
      lessThan(flutterWindow.indexOf('// Give Flutter')),
    );
    for (final field in [
      'cornerHRESULT',
      'borderHRESULT',
      'cornerPreferenceRequested',
      'renderingPolicyHRESULT',
      'frameExtensionHRESULT',
      'frameExtensionPhysicalPixels',
    ]) {
      expect(flutterWindow, contains(field));
    }
    expect(flutterWindow, contains('WM_NCHITTEST'));
    expect(
      flutterWindow,
      contains('custom_frame_enabled() ? sidravia_frame::kTop'),
    );
    expect(
      flutterWindow,
      contains('EncodableValue("topLogical"), EncodableValue(top)'),
    );
    expect(flutterWindow, contains('client.bottom / scale - top'));
    expect(flutterWindow, contains('setDarkMode'));
    expect(
      runner,
      contains('PhysicalMinimum(sidravia_frame::kMinimumWindowWidth'),
    );
    expect(
      runner,
      contains('PhysicalMinimum(sidravia_frame::kMinimumWindowHeight'),
    );
    expect(flutterWindow, contains('"sidravia/window"'));
    expect(flutterWindow, contains('call.method_name() == "minimize"'));
    expect(flutterWindow, contains('ShowWindow(window, SW_MINIMIZE)'));
    expect(flutterWindow, contains('call.method_name() == "close"'));
    expect(flutterWindow, contains('PostMessage(window, WM_CLOSE, 0, 0)'));
    expect(
      main,
      contains('Win32Window::Size size(sidravia_frame::kMinimumWindowWidth,'),
    );
    expect(main, contains('sidravia_frame::kMinimumWindowHeight'));
  });

  test('Windows runner owns the desktop presence surface', () {
    final main = File('windows/runner/main.cpp').readAsStringSync();
    final flutterWindow = File('windows/runner/flutter_window.cpp')
        .readAsStringSync();
    final header = File('windows/runner/flutter_window.h').readAsStringSync();
    final cmake = File('windows/runner/CMakeLists.txt').readAsStringSync();

    // Single-instance activation before Flutter bootstrap.
    expect(main, isNot(contains('CreateMutexW')));
    expect(flutterWindow, contains('call.method_name() == "initialize"'));
    expect(flutterWindow, contains('CreateMutexW'));
    expect(flutterWindow, contains('kSingleInstanceMutexName'));
    expect(flutterWindow, contains('kActivationMessageName'));
    expect(flutterWindow, contains('NamespaceScopedName'));
    expect(flutterWindow, contains('value >= \'A\' && value <= \'Z\''));
    expect(
      flutterWindow,
      contains('InitializeDesktopPresence(*namespace_value)'),
    );
    expect(flutterWindow, contains('activation_message_name_'));
    expect(flutterWindow, contains('single_instance_mutex_name_'));
    expect(flutterWindow, contains('ERROR_ALREADY_EXISTS'));
    expect(flutterWindow, contains('HWND_BROADCAST'));
    expect(flutterWindow, isNot(contains('FindWindowW')));
    expect(flutterWindow, contains('PostMessageW'));
    expect(flutterWindow, contains('CreateTrayIcon()'));

    // Hidden close versus explicit destroy.
    expect(flutterWindow, contains('WM_CLOSE'));
    expect(flutterWindow, contains('SW_HIDE'));
    expect(flutterWindow, contains('exit_armed_'));

    // Tray registration and menu dispatch use one native owner.
    final tray = File('windows/runner/tray_menu.cpp').readAsStringSync();
    expect(cmake, contains('"tray_menu.cpp"'));
    expect(tray, contains('Shell_NotifyIconW'));
    expect(tray, contains('NIM_ADD'));
    expect(tray, contains('NIM_SETVERSION'));
    expect(tray, contains('NIM_DELETE'));
    expect(tray, contains('NIM_SETFOCUS'));
    expect(tray, contains('Shell_NotifyIconW(NIM_MODIFY, &icon)'));
    expect(flutterWindow, contains('if (wparam == kTrayWatchTimer)'));
    expect(
      File('windows/runner/flutter_content_channels.cpp').readAsStringSync(),
      contains('sidravia/system-notifications'),
    );
    expect(flutterWindow, contains('TaskbarCreated'));
    final firstFrame = flutterWindow
        .split('SetNextFrameCallback')
        .last
        .split('ForceRedraw')
        .first;
    expect(
      firstFrame,
      matches(
        RegExp(
          r'StartWatchingTray\(\)[\s\S]*SetTimer\([\s\S]*kStartupTrayTimer[\s\S]*if \(waiting_for_startup_tray_\) return;[\s\S]*this->Show',
        ),
      ),
    );
    expect(
      flutterWindow,
      matches(
        RegExp(
          r'wparam == kStartupTrayTimer[\s\S]*CreateTrayIcon\(\)[\s\S]*ResolveStartupTrayWait\(true\)',
        ),
      ),
    );
    final taskbarRebuild = flutterWindow
        .split('message == taskbar_created_message_')
        .last
        .split('switch (message)')
        .first;
    expect(taskbarRebuild, contains('ResolveStartupTrayWait(false)'));
    expect(
      taskbarRebuild,
      matches(
        RegExp(
          r'CreateTrayIcon\(\)[\s\S]*RecoverFromUnavailableTray\(\)[\s\S]*PublishWindowState\(\)',
        ),
      ),
    );
    final recovery = tray
        .split('void FlutterWindow::RecoverFromUnavailableTray(')
        .last
        .split('void FlutterWindow::ShowTrayMenu')
        .first;
    expect(recovery, contains('exit_fallback_timer_ != 0'));
    expect(recovery, contains('if (!IsWindowVisible(window)) RestoreWindow()'));
    expect(
      recovery,
      contains(
        '"trayUnavailable", std::make_unique<flutter::EncodableValue>(true)',
      ),
    );
    expect(recovery, contains('"trayRecovered"'));
    expect(tray, contains('TrayFailure::registration && StartWatchingTray()'));
    expect(
      tray,
      contains('command != 0 && tray_failure_ == TrayFailure::menu'),
    );
    expect(tray, contains('RecoverFromUnavailableTray(TrayFailure::menu)'));
    final destruction = flutterWindow
        .split('void FlutterWindow::OnDestroy()')
        .last;
    expect(
      destruction,
      matches(
        RegExp(r'RemoveTrayIcon\(\)[\s\S]*flutter_controller_ = nullptr'),
      ),
    );
    expect(tray, contains('TrackPopupMenu'));
    expect(tray, contains('TPM_RETURNCMD'));
    expect(tray, contains('case WM_CONTEXTMENU:'));
    expect(tray, contains('case NIN_KEYSELECT:'));
    expect(tray, contains('case NIN_BALLOONUSERCLICK:'));
    expect(tray, contains('"trayAction"'));
    expect(tray, contains('RequestExplicitExit()'));
    expect(flutterWindow, contains('"publishTray"'));
    expect(flutterWindow, contains('"restoreMain"'));

    // Explicit exit flows through Dart before native destruction.
    expect(flutterWindow, contains('"sidravia/desktop"'));
    expect(flutterWindow, contains('"exitRequested"'));
    expect(flutterWindow, contains('call.method_name() == "destroy"'));
    expect(flutterWindow, contains('exit_request_pending_'));
    expect(flutterWindow, contains('SetTimer'));
    expect(flutterWindow, contains('WM_TIMER'));

    final request = flutterWindow
        .split('void FlutterWindow::RequestExplicitExit()')
        .last
        .split('bool FlutterWindow::BeginExplicitExit()')
        .first;
    expect(request, isNot(contains('SetTimer')));
    expect(request, isNot(contains('CompleteExplicitExit')));
    expect(request, contains('RestoreWindow()'));
    final begin = flutterWindow
        .split('bool FlutterWindow::BeginExplicitExit()')
        .last
        .split('void FlutterWindow::CancelExplicitExit()')
        .first;
    expect(begin, contains('if (!exit_request_pending_) return false'));
    expect(
      begin,
      matches(
        RegExp(
          r'::SetTimer[\s\S]*if \(exit_fallback_timer_ == 0\) return false;[\s\S]*CancelStartupTrayWait\(\)',
        ),
      ),
    );
    expect(flutterWindow, contains('call.method_name() == "beginExit"'));
    expect(flutterWindow, contains('call.method_name() == "cancelExit"'));
    expect(
      flutterWindow,
      contains('call.method_name() == "configurePreferences"'),
    );
    expect(flutterWindow, contains('arguments->size() != 2'));
    expect(flutterWindow, contains('if (!close_value || !hidden_value)'));
    expect(
      flutterWindow,
      matches(
        RegExp(
          r'case WM_CLOSE:\s*'
          r'if\s*\(desktop_presence_initialized_\s*&&\s*!exit_armed_\)\s*\{\s*'
          r'if\s*\(close_to_tray_\s*&&\s*StartWatchingTray\(\)\)\s*\{\s*'
          r'ShowWindow\(hwnd,\s*SW_HIDE\);\s*\}\s*else\s*\{\s*'
          r'PublishWindowState\(\);\s*RequestExplicitExit\(\);',
        ),
      ),
    );
    expect(flutterWindow, contains('if (!startup_hidden_.has_value())'));

    // Native channel is declared on the window.
    expect(header, contains('desktop_channel_'));
    expect(header, contains('CreateTrayIcon'));
    expect(header, contains('RestoreWindow'));
    expect(header, contains('desktop_presence_initialized_'));

    // The legacy frame channel and desktop presence share shell32 linkage.
    expect(cmake, contains('"shell32.lib"'));
  });
}
