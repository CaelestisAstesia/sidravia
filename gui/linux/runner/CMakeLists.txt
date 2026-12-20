cmake_minimum_required(VERSION 3.13)
project(runner LANGUAGES CXX)

# Define the application target. To change its name, change BINARY_NAME in the
# top-level CMakeLists.txt, not the value here, or `flutter run` will no longer
# work.
#
# Any new source files that you add to the application should be added here.
add_executable(${BINARY_NAME}
  "main.cc"
  "renderer_preference.cc"
  "installation_gate.cc"
  "layout_description.cc"
  "flutter_application.cc"
  "desktop_shell.cc"
  "system_notifications.cc"
  "announcement_window.cc"
  "announcement_link_policy.cc"
  "${FLUTTER_MANAGED_DIR}/generated_plugin_registrant.cc"
)

# Apply the standard set of build settings. This can be removed for applications
# that need different build settings.
apply_standard_settings(${BINARY_NAME})

# Add preprocessor definitions for the application ID.
add_definitions(-DAPPLICATION_ID="${APPLICATION_ID}")

# Add dependency libraries. Add any application-specific dependencies here.
target_link_libraries(${BINARY_NAME} PRIVATE flutter)
target_link_libraries(${BINARY_NAME} PRIVATE PkgConfig::GTK)

target_include_directories(${BINARY_NAME} PRIVATE "${CMAKE_SOURCE_DIR}")

pkg_check_modules(INDICATOR REQUIRED IMPORTED_TARGET ayatana-appindicator3-0.1)
pkg_check_modules(GMODULE REQUIRED IMPORTED_TARGET gmodule-2.0)
target_link_libraries(${BINARY_NAME} PRIVATE PkgConfig::INDICATOR PkgConfig::GMODULE)

include(wayland_window_icon.cmake)
sidravia_wayland_window_icon(${BINARY_NAME})

include(announcement_module.cmake)
sidravia_announcement_module("${CMAKE_CURRENT_SOURCE_DIR}")
apply_standard_settings(sidravia_announcement)
add_dependencies(${BINARY_NAME} sidravia_announcement)
