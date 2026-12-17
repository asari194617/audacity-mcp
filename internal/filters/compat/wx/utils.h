#pragma once

#include <algorithm>
#include <cassert>
#include <cmath>

#define wxMax(a, b) std::max((a), (b))
#define wxASSERT(expression) assert(expression)
#define DB_TO_LINEAR(db) std::pow(10.0, (db) / 20.0)
