#include "../../linux/runner/installation_gate.h"
#include "../../native/layout_description.h"

#include <glib.h>
#include <cassert>
#include <fcntl.h>
#include <sys/stat.h>
#include <unistd.h>

int main() {
  g_autofree gchar* executable = g_file_read_link("/proc/self/exe", nullptr);
  assert(executable);
  g_autofree gchar* directory = g_path_get_dirname(executable);
  g_autofree gchar* seal = g_build_filename(directory, "sidravia.update", nullptr);

  assert(sidravia_can_start());
  const int fd = open(seal, O_WRONLY | O_CREAT | O_EXCL | O_CLOEXEC, 0600);
  assert(fd >= 0);
  assert(close(fd) == 0);
  const bool admitted_while_sealed = sidravia_can_start();
  assert(unlink(seal) == 0);
  assert(!admitted_while_sealed);
  assert(sidravia_can_start());

  g_autofree gchar* layout = g_build_filename(directory, "sidravia.layout", nullptr);
  g_autofree gchar* legacy = g_build_filename(directory, "sidravia.portable", nullptr);
  std::string description;
  auto expect_failure = [&description](const char* expected) {
    const char* actual = ReadLayoutDescription(description);
    assert(actual && g_str_equal(actual, expected));
  };
  expect_failure("layout_missing");
  assert(mkfifo(layout, 0600) == 0);
  expect_failure("layout_invalid");
  assert(unlink(layout) == 0);
  assert(symlink(executable, layout) == 0);
  expect_failure("layout_invalid");
  assert(unlink(layout) == 0);
  const std::string oversize(257, 'x');
  assert(g_file_set_contents(layout, oversize.data(), oversize.size(), nullptr));
  expect_failure("layout_invalid");
  const std::string valid = "sidravia-layout-v1 portable gui\n";
  assert(g_file_set_contents(layout, valid.data(), valid.size(), nullptr));
  assert(ReadLayoutDescription(description) == nullptr && description == valid);
  assert(g_file_set_contents(legacy, "", 0, nullptr));
  expect_failure("layout_legacy_or_mixed");
  assert(unlink(legacy) == 0);
  assert(unlink(layout) == 0);
}
