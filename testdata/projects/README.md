# Project fixture

`tone.aup3` is a synthetic legacy Audacity 3.7.9 project with one mono track,
one clip, and a 440 Hz sine at 44,100 Hz. The clip contains 11,025 float32
samples at amplitude 0.25. The project catalog was encoded with Audacity
3.7.9's `ProjectSerializer`, and the sample block uses that version's SQLite
schema. It contains no recordings or personal data.

SHA-256 `63bd4d3a41bbb56fe80c9a0e725fcf396759e45de9d3e849e8cb32409bbea738`.

The engine integration test builds variants from this fixture, including two
tone clips at 0 and 0.75 seconds with a gap between them, a project with more
clips than the inspection limit, and projects with built-in or unavailable
realtime effects.

[Audacity 3.7.9 project serializer and schema](https://github.com/audacity/audacity/tree/86d74c770974b25188ca2f23bcce47c1181bd08a/libraries/lib-project-file-io)
