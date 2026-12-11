#include "announcement_window.h"
#include "announcement_link_policy.h"
#include "announcement_module.h"

#include <gmodule.h>
#include <string>

struct AnnouncementWindow {
  GtkWindow* parent;
  std::string icon;
  bool dark = false;
  const AnnouncementModule* module = nullptr;
  AnnouncementWebKit* webkit = nullptr;
  GtkWidget* unavailable = nullptr;
  std::string fallback_uri;
};

namespace {
const AnnouncementModule* LoadModule() {
  g_autofree gchar* executable = g_file_read_link("/proc/self/exe", nullptr);
  if (!executable || !g_path_is_absolute(executable)) return nullptr;
  g_autofree gchar* directory = g_path_get_dirname(executable);
  g_autofree gchar* path = g_build_filename(directory, "lib", "libsidravia_announcement.so", nullptr);
  auto* module = g_module_open(path, G_MODULE_BIND_LOCAL);
  if (!module) return nullptr;
  gpointer entry = nullptr;
  if (!g_module_symbol(module, "sidravia_announcement_module_v1", &entry) || !entry) {
    g_module_close(module);
    return nullptr;
  }
  const auto* api = reinterpret_cast<GetAnnouncementModule>(entry)();
  if (!api || !api->create || !api->open || !api->close || !api->set_dark || !api->free) {
    g_module_close(module);
    return nullptr;
  }
  // WebKitGTK registers process-wide types and callbacks on first use.
  g_module_make_resident(module);
  g_module_close(module);
  return api;
}

void ShowUnavailable(AnnouncementWindow* window, const char* uri) {
  window->fallback_uri = uri;
  auto* dialog = gtk_message_dialog_new(window->parent, GTK_DIALOG_DESTROY_WITH_PARENT,
      GTK_MESSAGE_WARNING, GTK_BUTTONS_CLOSE, "%s", "公告加载失败");
  window->unavailable = dialog;
  gtk_dialog_add_button(GTK_DIALOG(dialog), "在浏览器中打开学校页面", GTK_RESPONSE_ACCEPT);
  g_signal_connect(dialog, "destroy", G_CALLBACK(+[](GtkWidget*, gpointer data) {
    static_cast<AnnouncementWindow*>(data)->unavailable = nullptr;
  }), window);
  g_signal_connect(dialog, "response", G_CALLBACK(+[](GtkDialog* dialog, gint response, gpointer data) {
    auto* window = static_cast<AnnouncementWindow*>(data);
    if (response == GTK_RESPONSE_ACCEPT) {
      g_autoptr(GError) error = nullptr;
      if (!gtk_show_uri_on_window(GTK_WINDOW(dialog), window->fallback_uri.c_str(), GDK_CURRENT_TIME, &error)) {
        gtk_message_dialog_format_secondary_text(GTK_MESSAGE_DIALOG(dialog),
            "%s", "无法打开学校页面，请检查默认浏览器设置");
      }
      // Wayland exports the dialog's parent handle asynchronously.
      return;
    }
    gtk_widget_destroy(GTK_WIDGET(dialog));
  }), window);
  gtk_widget_show(dialog);
}
}  // namespace

AnnouncementWindow* announcement_window_new(GtkWindow* parent, const char* icon) {
  auto* window = new AnnouncementWindow;
  window->parent = parent;
  window->icon = icon ? icon : "";
  return window;
}

bool announcement_window_open(AnnouncementWindow* window, const char* uri, int width, int height) {
  if (!uri || !AnnouncementHttpUri(uri) || width < 1 || width > 4096 || height < 1 || height > 4096) return false;
  if (window->unavailable) gtk_widget_destroy(window->unavailable);
  if (!window->module) {
    window->module = LoadModule();
    if (!window->module) {
      ShowUnavailable(window, uri);
      return true;
    }
    window->webkit = window->module->create(window->parent, window->icon.c_str());
    window->module->set_dark(window->webkit, window->dark);
  }
  return window->module->open(window->webkit, uri, width, height);
}

void announcement_window_close(AnnouncementWindow* window) {
  if (window->unavailable) gtk_widget_destroy(window->unavailable);
  if (window->webkit) window->module->close(window->webkit);
}

void announcement_window_set_dark(AnnouncementWindow* window, bool dark) {
  window->dark = dark;
  if (window->webkit) window->module->set_dark(window->webkit, dark);
}

void announcement_window_free(AnnouncementWindow* window) {
  if (window->unavailable) gtk_widget_destroy(window->unavailable);
  if (window->webkit) window->module->free(window->webkit);
  delete window;
}
