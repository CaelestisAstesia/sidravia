#pragma once

#include <string>

// The Linux admission check uses the same bounded regular-file read for its
// native package marker.
const char* ReadInstallationMetadata(const char* directory, const char* name,
                                     std::string& description);
