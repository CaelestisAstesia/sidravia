#include "renderer_preference.h"
#include "../../native/layout_description.h"

#include <flutter_linux/flutter_linux.h>
#include <fcntl.h>
#include <sys/stat.h>
#include <unistd.h>

namespace {
// The engine chooses its renderer before Dart can load GuiPreferences.
// Mirror only Linux's installed/portable location and the explicit opt-out.
gchar* preference_path() {
  std::string layout;
  if (ReadLayoutDescription(layout)) return nullptr;
  const char* ns = g_getenv("SIDRAVIA_NAMESPACE");
  if (ns && *ns &&
      (!g_regex_match_simple("^[A-Za-z0-9_-][A-Za-z0-9._-]{0,63}\\z", ns, (GRegexCompileFlags)0, (GRegexMatchFlags)0) ||
       strstr(ns, "..") || g_str_has_suffix(ns, ".") ||
       !g_ascii_strcasecmp(ns, "prod") || !g_ascii_strcasecmp(ns, "production") ||
       !g_ascii_strcasecmp(ns, "default"))) return nullptr;

  g_autofree gchar* root = nullptr;
  if (layout == "sidravia-layout-v1 portable gui\n" ||
      layout == "sidravia-layout-v1 portable core\n") {
    g_autofree gchar* exe = g_file_read_link("/proc/self/exe", nullptr);
    if (!exe) return nullptr;
    g_autofree gchar* dir = g_path_get_dirname(exe);
    root = g_build_filename(dir, ns && *ns ? "" : "config", nullptr);
  } else if (layout == "sidravia-layout-v1 installed\n" ||
             layout == "sidravia-layout-v1 development\n") {
    const char* xdg = g_getenv("XDG_CONFIG_HOME");
    const char* home = g_getenv("HOME");
    if (xdg && g_path_is_absolute(xdg)) {
      root = g_build_filename(xdg, "Sidravia", nullptr);
    } else if (home && g_path_is_absolute(home)) {
      root = g_build_filename(home, ".config", "Sidravia", nullptr);
    }
  }
  if (!root) return nullptr;
  return ns && *ns
      ? g_build_filename(root, "namespaces", ns, "preferences.json", nullptr)
      : g_build_filename(root, "preferences.json", nullptr);
}
}  // namespace

void apply_renderer_preference() {
  g_autofree gchar* path = preference_path();
  if (!path) return;
  const int fd = open(path, O_RDONLY | O_CLOEXEC | O_NONBLOCK | O_NOFOLLOW);
  if (fd < 0) return;
  struct stat info = {};
  char bytes[8193];
  const bool valid = fstat(fd, &info) == 0 && S_ISREG(info.st_mode) &&
                     info.st_size > 0 && info.st_size < static_cast<off_t>(sizeof(bytes));
  const ssize_t n = valid ? read(fd, bytes, sizeof(bytes)) : -1;
  close(fd);
  if (n <= 0 || n != info.st_size || !g_utf8_validate(bytes, n, nullptr)) return;
  bytes[n] = '\0';
  g_autoptr(FlJsonMessageCodec) codec = fl_json_message_codec_new();
  g_autoptr(FlValue) settings = fl_json_message_codec_decode(codec, bytes, nullptr);
  if (!settings || fl_value_get_type(settings) != FL_VALUE_TYPE_MAP) return;
  auto* version = fl_value_lookup_string(settings, "schemaVersion");
  auto* enabled = fl_value_lookup_string(settings, "hardwareAcceleration");
  if (version && fl_value_get_type(version) == FL_VALUE_TYPE_INT &&
      fl_value_get_int(version) == 9 && enabled &&
      fl_value_get_type(enabled) == FL_VALUE_TYPE_BOOL && !fl_value_get_bool(enabled)) {
    g_setenv("FLUTTER_LINUX_RENDERER", "software", TRUE);
  }
}
