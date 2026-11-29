#pragma once

#include <string>

// Reads the fixed declaration next to the running executable. Returns a
// stable diagnostic code on failure and leaves interpretation to Dart.
const char* ReadLayoutDescription(std::string& description);
