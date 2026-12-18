cmake_minimum_required(VERSION 3.20)
project(sidravia_native_policy_tests LANGUAGES C CXX)
enable_testing()

# Geometry is platform-neutral and guards both Windows and GTK input boundaries.
add_executable(frame_geometry_test frame_geometry_test.cpp)
set(policies frame_geometry)

if(WIN32 AND MSVC)
  add_executable(frame_decoration_test frame_decoration_test.cpp)
  add_executable(announcement_link_policy_test
    announcement_link_policy_test.cpp
    ../../windows/runner/announcement_link_policy.cpp)
  target_include_directories(announcement_link_policy_test PRIVATE ../../windows/runner)
  target_link_libraries(announcement_link_policy_test PRIVATE urlmon ole32)
  add_executable(installation_gate_test installation_gate_windows_test.cpp
    ../../windows/runner/installation_gate.cpp)
  target_link_libraries(installation_gate_test PRIVATE advapi32)
  list(APPEND policies frame_decoration announcement_link_policy installation_gate)
elseif(CMAKE_SYSTEM_NAME STREQUAL "Linux")
  find_package(PkgConfig REQUIRED)
  pkg_check_modules(GLIB REQUIRED IMPORTED_TARGET glib-2.0)
  pkg_check_modules(WEBKIT REQUIRED IMPORTED_TARGET webkit2gtk-4.1)
  add_executable(announcement_link_policy_test
    announcement_link_policy_test.cpp
    ../../linux/runner/announcement_link_policy.cc)
  target_include_directories(announcement_link_policy_test PRIVATE ../../linux/runner)
  target_link_libraries(announcement_link_policy_test PRIVATE PkgConfig::GLIB)
  list(APPEND policies announcement_link_policy installation_gate)
  add_executable(installation_gate_test linux_installation_gate_test.cpp
    ../../linux/runner/installation_gate.cc
    ../../linux/runner/layout_description.cc)
  set_target_properties(installation_gate_test PROPERTIES
    RUNTIME_OUTPUT_DIRECTORY "${CMAKE_CURRENT_BINARY_DIR}/installation_gate_fixture")
  target_link_libraries(installation_gate_test PRIVATE PkgConfig::GLIB)
  add_executable(announcement_window_integration
    announcement_window_integration.cpp
    ../../linux/runner/announcement_window.cc
    ../../linux/runner/announcement_link_policy.cc)
  pkg_check_modules(GMODULE REQUIRED IMPORTED_TARGET gmodule-2.0)
  target_link_libraries(announcement_window_integration PRIVATE PkgConfig::WEBKIT PkgConfig::GMODULE)
  include(../../linux/runner/wayland_window_icon.cmake)
  include(../../linux/runner/announcement_module.cmake)
  sidravia_announcement_module("${CMAKE_CURRENT_SOURCE_DIR}/../../linux/runner")
  set_target_properties(sidravia_announcement PROPERTIES
    LIBRARY_OUTPUT_DIRECTORY "${CMAKE_CURRENT_BINARY_DIR}/lib")
  add_dependencies(announcement_window_integration sidravia_announcement)
else()
  message(FATAL_ERROR "Policy tests support Windows MSVC or native Linux geometry")
endif()

foreach(policy ${policies})
  target_compile_features(${policy}_test PRIVATE cxx_std_17)
  if(MSVC)
    target_compile_options(${policy}_test PRIVATE /UNDEBUG)
  else()
    target_compile_options(${policy}_test PRIVATE -UNDEBUG)
  endif()
  add_test(NAME ${policy} COMMAND ${policy}_test)
endforeach()
