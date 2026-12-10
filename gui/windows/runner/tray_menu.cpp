#include "flutter_window.h"

#include <shellapi.h>
#include <windowsx.h>

#include <cwchar>

#include "resource.h"

namespace {
constexpr UINT kTrayIconId = 1;
constexpr UINT kTrayWatchIntervalMs = 2000;
enum MenuItem : UINT { kStatus = 1, kConnection, kOpenMain, kExit };

NOTIFYICONDATAW TrayIcon(HWND window) {
  NOTIFYICONDATAW icon{};
  icon.cbSize = sizeof(icon);
  icon.hWnd = window;
  icon.uID = kTrayIconId;
  return icon;
}

template <typename T>
const T* Field(const flutter::EncodableMap& map, const char* key) {
  const auto field = map.find(flutter::EncodableValue(key));
  return field == map.end() ? nullptr : std::get_if<T>(&field->second);
}

const flutter::EncodableMap* ConnectionAction(
    const flutter::EncodableMap& presentation, const char* key, bool stop_only) {
  const auto* action = Field<flutter::EncodableMap>(presentation, key);
  if (!action) return nullptr;
  const auto* kind = Field<std::string>(*action, "kind");
  const auto* connection = Field<std::string>(*action, "connectionKind");
  if (kind && *kind == "chooseConfiguration" && !stop_only) return action;
  if (!kind || *kind != "connection" || !connection) return nullptr;
  if (*connection == "stop" ||
      (!stop_only && (*connection == "start" || *connection == "reconnect"))) {
    return action;
  }
  return nullptr;
}
}  // namespace

void FlutterWindow::CreateTrayIcon() {
  auto icon = TrayIcon(GetHandle());
  icon.uFlags = NIF_MESSAGE | NIF_ICON | NIF_TIP | NIF_SHOWTIP;
  icon.uCallbackMessage = kTrayCallbackMessage;
  icon.hIcon = LoadIconW(GetModuleHandleW(nullptr),
                        MAKEINTRESOURCEW(IDI_APP_ICON));
  wcscpy_s(icon.szTip, L"Sidravia");
  // TaskbarCreated can also arrive after a primary-display DPI change.
  const bool registered = icon.hWnd && taskbar_created_message_ && icon.hIcon &&
      (Shell_NotifyIconW(NIM_ADD, &icon) ||
       Shell_NotifyIconW(NIM_MODIFY, &icon));
  icon.uVersion = NOTIFYICON_VERSION_4;
  tray_available_ = registered && Shell_NotifyIconW(NIM_SETVERSION, &icon);
  if (registered && !tray_available_) RemoveTrayIcon();
  if (tray_failure_ == TrayFailure::registration && StartWatchingTray()) {
    ReportTrayRecovered();
  }
}

void FlutterWindow::RemoveTrayIcon() {
  tray_available_ = false;
  auto icon = TrayIcon(GetHandle());
  if (icon.hWnd) {
    KillTimer(icon.hWnd, kTrayWatchTimer);
    Shell_NotifyIconW(NIM_DELETE, &icon);
  }
}

bool FlutterWindow::CheckTrayIcon() {
  if (!tray_available_) return false;
  auto icon = TrayIcon(GetHandle());
  // Ask Shell about the registration even if the icon sits in the overflow.
  icon.uFlags = NIF_TIP | NIF_SHOWTIP;
  wcscpy_s(icon.szTip, L"Sidravia");
  if (icon.hWnd && Shell_NotifyIconW(NIM_MODIFY, &icon)) return true;
  RemoveTrayIcon();
  return false;
}

bool FlutterWindow::StartWatchingTray() {
  if (!CheckTrayIcon()) return false;
  if (SetTimer(GetHandle(), kTrayWatchTimer, kTrayWatchIntervalMs, nullptr)) {
    return true;
  }
  RemoveTrayIcon();
  return false;
}

void FlutterWindow::RecoverFromUnavailableTray(TrayFailure failure) {
  const HWND window = GetHandle();
  if (!window || destroying_ || exit_armed_ || exit_fallback_timer_ != 0) return;
  // Shell registration alone cannot confirm that a failed menu works again.
  if (tray_failure_ != TrayFailure::menu) tray_failure_ = failure;
  if (!IsWindowVisible(window)) RestoreWindow();
  if (desktop_channel_) {
    desktop_channel_->InvokeMethod(
        "trayUnavailable", std::make_unique<flutter::EncodableValue>(true));
  }
}

void FlutterWindow::ReportTrayRecovered() {
  tray_failure_ = TrayFailure::none;
  if (desktop_channel_) desktop_channel_->InvokeMethod("trayRecovered", nullptr);
}

void FlutterWindow::ShowTrayMenu(POINT anchor) {
  const HWND window = GetHandle();
  if (!window || tray_menu_open_ || exit_request_pending_) return;
  const auto* title = Field<std::string>(tray_presentation_, "statusTitle");
  auto status = title ? Utf8ToUtf16(*title) : std::wstring();
  if (status.empty()) status = L"\u6b63\u5728\u521d\u59cb\u5316";
  // Prefer stopping automatic retries when the user has only one action here.
  const auto* action = ConnectionAction(
      tray_presentation_, "secondaryAction", true);
  const auto* enabled = Field<bool>(tray_presentation_, "secondaryEnabled");
  const char* label_key = "secondaryLabel";
  if (!action || !enabled || !*enabled) {
    action = ConnectionAction(tray_presentation_, "primaryAction", false);
    enabled = Field<bool>(tray_presentation_, "primaryEnabled");
    label_key = "primaryLabel";
  }
  const auto* label = Field<std::string>(tray_presentation_, label_key);
  const auto label_text = action && label ? Utf8ToUtf16(*label) : std::wstring();
  // The menu runs its own message loop. Copy the matching intent before
  // dispatch so a newly published presentation cannot retarget this selection.
  const bool can_connect = action && enabled && *enabled && !label_text.empty();
  const auto selection = can_connect ? *action : flutter::EncodableMap{};
  HMENU menu = CreatePopupMenu();
  const bool populated = menu &&
      AppendMenuW(menu, MF_STRING | MF_GRAYED, kStatus, status.c_str()) &&
      AppendMenuW(menu, MF_SEPARATOR, 0, nullptr) &&
      AppendMenuW(menu, MF_STRING | (can_connect ? MF_ENABLED : MF_GRAYED),
                  kConnection, label_text.empty() ? L"\u8fde\u63a5" : label_text.c_str()) &&
      AppendMenuW(menu, MF_STRING, kOpenMain, L"\u6253\u5f00\u4e3b\u754c\u9762") &&
      AppendMenuW(menu, MF_STRING, kExit, L"\u9000\u51fa");
  if (!populated) {
    if (menu) DestroyMenu(menu);
    RecoverFromUnavailableTray(TrayFailure::menu);
    return;
  }

  tray_menu_open_ = true;
  SetForegroundWindow(window);
  const UINT alignment = GetSystemMetrics(SM_MENUDROPALIGNMENT)
      ? TPM_RIGHTALIGN : TPM_LEFTALIGN;
  SetLastError(ERROR_SUCCESS);
  const UINT command = static_cast<UINT>(TrackPopupMenu(
      menu, TPM_RETURNCMD | TPM_NONOTIFY | TPM_RIGHTBUTTON | alignment,
      anchor.x, anchor.y, 0, window, nullptr));
  const DWORD error = command == 0 ? GetLastError() : ERROR_SUCCESS;
  PostMessageW(window, WM_NULL, 0, 0);
  DestroyMenu(menu);
  tray_menu_open_ = false;
  if (destroying_ || exit_request_pending_ || !tray_available_) return;
  if (command != 0 && tray_failure_ == TrayFailure::menu) {
    ReportTrayRecovered();
  }

  switch (command) {
    case kConnection:
      if (desktop_channel_ && !selection.empty()) {
        desktop_channel_->InvokeMethod(
            "trayAction", std::make_unique<flutter::EncodableValue>(selection));
      }
      break;
    case kOpenMain:
      RestoreWindow();
      break;
    case kExit:
      RequestExplicitExit();
      break;
    case 0: {
      if (error != ERROR_SUCCESS) {
        RecoverFromUnavailableTray(TrayFailure::menu);
      } else {
        auto icon = TrayIcon(window);
        Shell_NotifyIconW(NIM_SETFOCUS, &icon);
      }
      break;
    }
  }
}

void FlutterWindow::HandleTrayMessage(WPARAM wparam, LPARAM lparam) {
  if (!tray_available_ || HIWORD(lparam) != kTrayIconId) return;
  switch (LOWORD(lparam)) {
    case WM_LBUTTONUP:
    case NIN_SELECT:
    case NIN_BALLOONUSERCLICK:
      RestoreWindow();
      break;
    case NIN_KEYSELECT:
      ShowTrayMenu({GET_X_LPARAM(wparam), GET_Y_LPARAM(wparam)});
      break;
    case WM_CONTEXTMENU: {
      NOTIFYICONIDENTIFIER icon{};
      icon.cbSize = sizeof(icon);
      icon.hWnd = GetHandle();
      icon.uID = kTrayIconId;
      RECT rect{};
      POINT anchor{};
      if (SUCCEEDED(Shell_NotifyIconGetRect(&icon, &rect))) {
        anchor = {rect.left, rect.top};
      } else if (!GetCursorPos(&anchor)) {
        RecoverFromUnavailableTray(TrayFailure::menu);
        break;
      }
      ShowTrayMenu(anchor);
      break;
    }
  }
}
