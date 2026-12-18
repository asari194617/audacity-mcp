"""Construct disposable Audacity project fixtures from the synthetic AUP3 tone."""

from contextlib import closing
import shutil
import sqlite3
import struct


def add_clip_tracks(source, destination, clip_starts_by_track):
    """Build tracks by reusing the synthetic tone clip at different offsets."""
    shutil.copyfile(source, destination)
    with closing(sqlite3.connect(destination)) as database:
        (doc,) = database.execute("SELECT doc FROM project").fetchone()
        # Field IDs in tone.aup3: wavetrack=4, waveclip=9, offset=10.
        track_open, track_close = struct.pack("<BH", 1, 4), struct.pack("<BH", 2, 4)
        clip_open, clip_close = struct.pack("<BH", 1, 9), struct.pack("<BH", 2, 9)
        track_begin = doc.index(track_open)
        track_end = doc.index(track_close) + len(track_close)
        clip_begin = doc.index(clip_open, track_begin, track_end)
        clip_end = doc.index(clip_close, clip_begin, track_end) + len(clip_close)
        clip = doc[clip_begin:clip_end]
        offset_field = struct.pack("<BHdi", 10, 10, 0.0, -1)
        assert clip.count(offset_field) == 1
        tracks = []
        for starts in clip_starts_by_track:
            clips = b"".join(clip.replace(offset_field, struct.pack("<BHdi", 10, 10, start, -1)) for start in starts)
            tracks.append(doc[track_begin:clip_begin] + clips + doc[clip_end:track_end])
        database.execute("UPDATE project SET doc = ?", (doc[:track_begin] + b"".join(tracks) + doc[track_end:],))
        database.commit()


def add_realtime_effects(source, destination, track=None, master=None):
    """Insert effect stacks into the synthetic single-track AUP3 fixture."""
    shutil.copyfile(source, destination)
    with closing(sqlite3.connect(destination)) as database:
        dictionary, doc = database.execute("SELECT dict, doc FROM project").fetchone()
        # ProjectSerializer's legacy binary XML stores its name dictionary
        # ahead of the document. The tone fixture uses UTF-32LE strings.
        assert dictionary.startswith(b"\x00\x04")
        names = {}
        offset = 2
        while offset < len(dictionary):
            kind, index, length = struct.unpack_from("<BHH", dictionary, offset)
            assert kind == 15 and index == len(names)
            offset += 5
            names[dictionary[offset:offset + length].decode("utf-32le")] = index
            offset += length

        def field(kind, name):
            nonlocal dictionary
            if name not in names:
                encoded = name.encode("utf-32le")
                names[name] = len(names)
                dictionary += struct.pack("<BHH", 15, names[name], len(encoded)) + encoded
            return struct.pack("<BH", kind, names[name])

        def element(name, content):
            return field(1, name) + content + field(2, name)

        def attribute(name, value):
            if isinstance(value, bool):
                return field(5, name) + bytes([value])
            encoded = value.encode("utf-32le")
            return field(3, name) + struct.pack("<I", len(encoded)) + encoded

        def effect_stack(effect_id, active, enabled, settings=()):
            parameters = b"".join(
                element("parameter", attribute("name", name) + attribute("value", value))
                for name, value in settings
            )
            attributes = attribute("active", enabled) + attribute("id", effect_id)
            effect = element("effect", attributes + element("parameters", parameters))
            return element("effects", attribute("active", active) + effect)

        for tag, stack in [("wavetrack", track), ("project", master)]:
            if stack is not None:
                closing_tag = field(2, tag)
                assert doc.count(closing_tag) == 1, tag
                doc = doc.replace(closing_tag, effect_stack(*stack) + closing_tag, 1)
        database.execute("UPDATE project SET dict = ?, doc = ?", (dictionary, doc))
        database.commit()
