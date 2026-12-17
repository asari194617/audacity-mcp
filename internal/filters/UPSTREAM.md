# Audacity source

The unmodified Biquad.cpp and Biquad.h files were taken from
Audacity 4.0.2, commit 7472497768314bcd4c641ef6dc91e366d92b2fcc.

- [Upstream Biquad implementation](https://github.com/audacity/audacity/tree/7472497768314bcd4c641ef6dc91e366d92b2fcc/au3/libraries/au3-math)
- [Audacity license](../../LICENSES/Audacity.txt)

The local compatibility headers provide the narrow container and utility
surface those files expect. The C wrapper creates an independent
Butterworth cascade and history for each audio channel and file.
