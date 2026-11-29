#include "layout_description.h"
#include "../../native/layout_description.h"

#include <fcntl.h>
#include <glib.h>
#include <sys/stat.h>
#include <unistd.h>

#include <cerrno>

const char* ReadInstallationMetadata(const char* directory, const char* name,
                                     std::string& description) {
  g_autofree gchar* path = g_build_filename(directory, name, nullptr);
  struct stat info = {};
  const int fd = open(path, O_RDONLY | O_CLOEXEC | O_NOFOLLOW | O_NONBLOCK);
  if (fd < 0) {
    if (errno == ENOENT) return "layout_missing";
    if (errno == ELOOP) return "layout_invalid";
    return "layout_read_failed";
  }
  char bytes[257];
  const char* failure = nullptr;
  ssize_t size = 0;
  if (fstat(fd, &info) != 0) {
    failure = "layout_read_failed";
  } else if (!S_ISREG(info.st_mode) || info.st_size > 256) {
    failure = "layout_invalid";
  } else {
    do {
      size = read(fd, bytes, sizeof(bytes));
    } while (size < 0 && errno == EINTR);
    if (size < 0) failure = "layout_read_failed";
    else if (size != info.st_size || size > 256) failure = "layout_invalid";
  }
  close(fd);
  if (!failure) description.assign(bytes, size);
  return failure;
}

const char* ReadLayoutDescription(std::string& description) {
  g_autofree gchar* executable = g_file_read_link("/proc/self/exe", nullptr);
  if (!executable) return "layout_read_failed";
  g_autofree gchar* directory = g_path_get_dirname(executable);
  g_autofree gchar* legacy =
      g_build_filename(directory, "sidravia.portable", nullptr);
  struct stat info = {};
  if (lstat(legacy, &info) == 0) return "layout_legacy_or_mixed";
  if (errno != ENOENT) return "layout_read_failed";

  return ReadInstallationMetadata(directory, "sidravia.layout", description);
}
