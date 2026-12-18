#ifndef SIDRAVIA_LINUX_ANNOUNCEMENT_MODULE_H_
#define SIDRAVIA_LINUX_ANNOUNCEMENT_MODULE_H_

#include <gtk/gtk.h>

struct AnnouncementWebKit;
struct AnnouncementModule {
  AnnouncementWebKit* (*create)(GtkWindow*, const char*);
  bool (*open)(AnnouncementWebKit*, const char*, int, int);
  void (*close)(AnnouncementWebKit*);
  void (*set_dark)(AnnouncementWebKit*, bool);
  void (*free)(AnnouncementWebKit*);
};
using GetAnnouncementModule = const AnnouncementModule* (*)();

#endif
