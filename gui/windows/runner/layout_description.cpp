#include "../../native/layout_description.h"

#include <windows.h>

const char* ReadLayoutDescription(std::string& description) {
  std::wstring executable(32768, L'\0');
  const DWORD length = GetModuleFileNameW(
      nullptr, executable.data(), static_cast<DWORD>(executable.size()));
  if (!length || length >= executable.size()) return "layout_read_failed";
  executable.resize(length);
  const auto separator = executable.find_last_of(L"\\/");
  if (separator == std::wstring::npos) return "layout_read_failed";
  const auto directory = executable.substr(0, separator + 1);
  if (GetFileAttributesW((directory + L"sidravia.portable").c_str()) !=
      INVALID_FILE_ATTRIBUTES) {
    return "layout_legacy_or_mixed";
  }
  if (GetLastError() != ERROR_FILE_NOT_FOUND) return "layout_read_failed";

  const auto path = directory + L"sidravia.layout";
  HANDLE file = CreateFileW(
      path.c_str(), GENERIC_READ, FILE_SHARE_READ | FILE_SHARE_DELETE, nullptr,
      OPEN_EXISTING, FILE_FLAG_OPEN_REPARSE_POINT | FILE_FLAG_BACKUP_SEMANTICS,
      nullptr);
  if (file == INVALID_HANDLE_VALUE) {
    return GetLastError() == ERROR_FILE_NOT_FOUND ? "layout_missing"
                                                 : "layout_read_failed";
  }
  BY_HANDLE_FILE_INFORMATION info = {};
  char bytes[257];
  DWORD size = 0;
  const char* failure = nullptr;
  if (!GetFileInformationByHandle(file, &info)) {
    failure = "layout_read_failed";
  } else if (GetFileType(file) != FILE_TYPE_DISK ||
             (info.dwFileAttributes &
              (FILE_ATTRIBUTE_DIRECTORY | FILE_ATTRIBUTE_REPARSE_POINT)) ||
             info.nFileSizeHigh || info.nFileSizeLow > 256) {
    failure = "layout_invalid";
  } else if (!ReadFile(file, bytes, sizeof(bytes), &size, nullptr)) {
    failure = "layout_read_failed";
  } else if (size != info.nFileSizeLow || size > 256) {
    failure = "layout_invalid";
  }
  CloseHandle(file);
  if (!failure) description.assign(bytes, size);
  return failure;
}
