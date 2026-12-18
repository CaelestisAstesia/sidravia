# Build the same private announcement module for the runner and its native fixture.
function(sidravia_announcement_module source_dir)
  pkg_check_modules(WEBKIT REQUIRED IMPORTED_TARGET webkit2gtk-4.1)
  pkg_check_modules(GMODULE REQUIRED IMPORTED_TARGET gmodule-2.0)
  add_library(sidravia_announcement MODULE
    "${source_dir}/announcement_webkit.cc"
    "${source_dir}/announcement_link_policy.cc")
  target_compile_features(sidravia_announcement PRIVATE cxx_std_17)
  set_target_properties(sidravia_announcement PROPERTIES CXX_VISIBILITY_PRESET hidden)
  target_link_libraries(sidravia_announcement PRIVATE PkgConfig::WEBKIT PkgConfig::GMODULE)
  sidravia_wayland_window_icon(sidravia_announcement)
endfunction()
