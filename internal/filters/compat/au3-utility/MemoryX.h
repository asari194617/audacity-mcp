#pragma once

#include <cstddef>
#include <vector>

#define MATH_API

template <class T> struct ArrayOf : std::vector<T> {
    ArrayOf(std::size_t size, bool) : std::vector<T>(size) {}
};
