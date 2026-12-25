#pragma once

#include "framework/global/types/string.h"

namespace muse {
// The pinned AU3 project accessor concatenates a literal error prefix with a
// Muse string. Its normal Qt build uses an implicit QString conversion here.
inline std::string operator+(const char* prefix, const String& suffix)
{
    return prefix + suffix.toStdString();
}
}
