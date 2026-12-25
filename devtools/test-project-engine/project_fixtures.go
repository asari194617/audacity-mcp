package main

import (
	"bytes"
	"encoding/binary"
	"math"
	"strings"
)

// addClipTracks builds tracks by reusing the synthetic clip at different
// offsets. The serialized field IDs below are specific to the tone fixture.
func addClipTracks(source, destination string, offsets [][]float64) {
	copyFile(source, destination)
	db := openDB(destination)
	defer db.close()
	document := db.blobs("SELECT doc FROM project")[0]
	trackOpen, trackClose := []byte{1, 4, 0}, []byte{2, 4, 0}
	clipOpen, clipClose := []byte{1, 9, 0}, []byte{2, 9, 0}
	trackBegin := bytes.Index(document, trackOpen)
	trackEnd := bytes.Index(document, trackClose)
	require(trackBegin >= 0 && trackEnd > trackBegin, "missing track in ", source)
	trackEnd += len(trackClose)
	track := document[trackBegin:trackEnd]
	clipBegin, clipEnd := bytes.Index(track, clipOpen), bytes.Index(track, clipClose)
	require(clipBegin >= 0 && clipEnd > clipBegin, "missing clip in ", source)
	clipEnd += len(clipClose)
	clip := track[clipBegin:clipEnd]
	offset := make([]byte, 15)
	offset[0], offset[1] = 10, 10
	binary.LittleEndian.PutUint32(offset[11:], math.MaxUint32)
	require(bytes.Count(clip, offset) == 1, "missing clip offset in ", source)

	var edited bytes.Buffer
	edited.Write(document[:trackBegin])
	for _, starts := range offsets {
		edited.Write(track[:clipBegin])
		for _, start := range starts {
			field := bytes.Clone(offset)
			binary.LittleEndian.PutUint64(field[3:], math.Float64bits(start))
			edited.Write(bytes.Replace(clip, offset, field, 1))
		}
		edited.Write(track[clipEnd:])
	}
	edited.Write(document[trackEnd:])
	db.exec("UPDATE project SET doc = ?", edited.Bytes())
}

type fixtureEffect struct {
	id       string
	active   bool
	enabled  bool
	settings [][2]string
}

// The tone fixture uses UTF-32LE strings in the Audacity legacy binary XML
// dictionary, attribute values, and parameter names.
func putUTF32(value string) []byte {
	var result []byte
	for _, character := range value {
		result = binary.LittleEndian.AppendUint32(result, uint32(character))
	}
	return result
}

func getUTF32(value []byte) string {
	require(len(value)%4 == 0, "invalid UTF-32LE string in fixture")
	var result strings.Builder
	for i := 0; i < len(value); i += 4 {
		result.WriteRune(rune(binary.LittleEndian.Uint32(value[i:])))
	}
	return result.String()
}

func addRealtimeEffects(source, destination string, track, master *fixtureEffect) {
	copyFile(source, destination)
	db := openDB(destination)
	defer db.close()
	row := db.blobs("SELECT dict, doc FROM project")
	dictionary, document := row[0], row[1]
	require(bytes.HasPrefix(dictionary, []byte{0, 4}), "invalid project dictionary in ", source)

	names := make(map[string]uint16)
	for offset := 2; offset < len(dictionary); {
		require(offset+5 <= len(dictionary), "truncated project dictionary in ", source)
		index := binary.LittleEndian.Uint16(dictionary[offset+1:])
		size := int(binary.LittleEndian.Uint16(dictionary[offset+3:]))
		require(dictionary[offset] == 15 && int(index) == len(names) &&
			offset+5+size <= len(dictionary), "invalid project dictionary field in ", source)
		offset += 5
		names[getUTF32(dictionary[offset:offset+size])] = index
		offset += size
	}

	field := func(kind byte, name string) []byte {
		index, ok := names[name]
		if !ok {
			encoded := putUTF32(name)
			index = uint16(len(names))
			names[name] = index
			dictionary = append(dictionary, 15)
			dictionary = binary.LittleEndian.AppendUint16(dictionary, index)
			dictionary = binary.LittleEndian.AppendUint16(dictionary, uint16(len(encoded)))
			dictionary = append(dictionary, encoded...)
		}
		return binary.LittleEndian.AppendUint16([]byte{kind}, index)
	}
	element := func(name string, content []byte) []byte {
		return bytes.Join([][]byte{field(1, name), content, field(2, name)}, nil)
	}
	booleanAttribute := func(name string, value bool) []byte {
		var flag byte
		if value {
			flag = 1
		}
		return append(field(5, name), flag)
	}
	stringAttribute := func(name, value string) []byte {
		encoded := putUTF32(value)
		header := binary.LittleEndian.AppendUint32(field(3, name), uint32(len(encoded)))
		return append(header, encoded...)
	}

	for _, entry := range []struct {
		tag    string
		effect *fixtureEffect
	}{{"wavetrack", track}, {"project", master}} {
		effect := entry.effect
		if effect == nil {
			continue
		}
		closing := field(2, entry.tag)
		require(bytes.Count(document, closing) == 1, "missing project element: ", entry.tag)
		var parameters []byte
		for _, setting := range effect.settings {
			attributes := append(stringAttribute("name", setting[0]), stringAttribute("value", setting[1])...)
			parameters = append(parameters, element("parameter", attributes)...)
		}
		attributes := append(booleanAttribute("active", effect.enabled), stringAttribute("id", effect.id)...)
		encoded := element("effect", append(attributes, element("parameters", parameters)...))
		stack := element("effects", append(booleanAttribute("active", effect.active), encoded...))
		document = bytes.Replace(document, closing, append(stack, closing...), 1)
	}
	db.exec("UPDATE project SET dict = ?, doc = ?", dictionary, document)
}
