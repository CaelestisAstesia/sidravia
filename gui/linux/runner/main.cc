#include "flutter_application.h"
#include "installation_gate.h"
#include "renderer_preference.h"
#include <cstdio>
#include <cstring>

int main(int argc, char** argv) {
  if (argc == 2 && std::strcmp(argv[1], "--help") == 0) {
    std::puts("Usage: sidravia_gui [--start-hidden | --start-visible] [--skip-auto-login]");
    return 0;
  }
  if (!sidravia_can_start()) {
    std::fputs("Sidravia: installation maintenance is active or startup admission is unavailable.\n", stderr);
    return 1;
  }
  apply_renderer_preference();
  g_autoptr(MyApplication) app = my_application_new();
  return g_application_run(G_APPLICATION(app), argc, argv);
}
