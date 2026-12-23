package audio

import (
	"errors"
	"fmt"
	"io"
	"sort"

	"github.com/asari194617/audacity-tools/internal/timeline"
)

const maxTimelinePieces = 8192

// Every piece is a source byte interval or virtual zero-filled audio. Editing
// splits and copies pieces instead of decoding or buffering entire files.
type timelinePiece struct {
	offset int64
	bytes  int64
	silent bool
}

func timelineSlice(pieces []timelinePiece, start, end int64) []timelinePiece {
	var result []timelinePiece
	var position int64
	for _, piece := range pieces {
		next := position + piece.bytes
		first, last := max(position, start), min(next, end)
		if first < last {
			result = append(result, timelinePiece{
				offset: piece.offset + first - position,
				bytes:  last - first,
				silent: piece.silent,
			})
		}
		if next >= end {
			break
		}
		position = next
	}
	return result
}

func replaceTimeline(pieces []timelinePiece, length, start, end int64, insert []timelinePiece) []timelinePiece {
	result := timelineSlice(pieces, 0, start)
	result = append(result, insert...)
	return append(result, timelineSlice(pieces, end, length)...)
}

func buildTimeline(w wave, start, end int64, edits []timeline.Edit) ([]timelinePiece, int64, error) {
	width := int64(w.frameBytes())
	frames := end - start
	pieces := []timelinePiece{{offset: w.dataOffset + start*width, bytes: frames * width}}
	if len(edits) > timeline.MaxEdits {
		return nil, 0, fmt.Errorf("at most %d range edits per job are supported", timeline.MaxEdits)
	}
	for index, edit := range edits {
		bounds, err := edit.Resolve(w.rate, frames)
		if err != nil {
			return nil, 0, fmt.Errorf("range edit %d: %w", index+1, err)
		}
		length := frames * width
		first, last, at := bounds.Start*width, bounds.End*width, bounds.At*width
		duration := bounds.Duration * width
		silence := []timelinePiece{{bytes: duration, silent: true}}
		switch edit.Type {
		case timeline.Delete:
			pieces = replaceTimeline(pieces, length, first, last, nil)
			frames -= bounds.Duration
		case timeline.Silence, timeline.SplitDelete:
			pieces = replaceTimeline(pieces, length, first, last, silence)
		case timeline.InsertSilence:
			pieces = replaceTimeline(pieces, length, at, at, silence)
			frames += bounds.Duration
		case timeline.CopyFromRange:
			copied := timelineSlice(pieces, first, last)
			pieces = replaceTimeline(pieces, length, at, at, copied)
			frames += bounds.Duration
		case timeline.CutAndPaste:
			copied := timelineSlice(pieces, first, last)
			pieces = replaceTimeline(pieces, length, first, last, nil)
			pieces = replaceTimeline(pieces, length-duration, at, at, copied)
		}
		if len(pieces) > maxTimelinePieces {
			return nil, 0, errors.New("range edit plan has too many audio pieces")
		}
	}
	if frames == 0 {
		return nil, 0, errors.New("the edited WAV must contain at least one frame")
	}
	return pieces, frames, nil
}

type timelineReader struct {
	source io.ReaderAt
	pieces []timelinePiece
	ends   []int64
}

func newTimelineReader(source io.ReaderAt, pieces []timelinePiece) *timelineReader {
	reader := &timelineReader{source: source, pieces: pieces, ends: make([]int64, len(pieces))}
	var total int64
	for index, piece := range pieces {
		total += piece.bytes
		reader.ends[index] = total
	}
	return reader
}

func (r *timelineReader) ReadAt(p []byte, offset int64) (int, error) {
	if offset < 0 {
		return 0, errors.New("negative timeline offset")
	}
	index := sort.Search(len(r.ends), func(index int) bool { return r.ends[index] > offset })
	read := 0
	for index < len(r.pieces) && read < len(p) {
		piece := r.pieces[index]
		local := offset - (r.ends[index] - piece.bytes)
		count := int(min(int64(len(p)-read), piece.bytes-local))
		target := p[read : read+count]
		if piece.silent {
			clear(target)
		} else {
			n, err := r.source.ReadAt(target, piece.offset+local)
			if err != nil {
				return read + n, err
			}
			if n != count {
				return read + n, io.ErrUnexpectedEOF
			}
		}
		read += count
		offset += int64(count)
		index++
	}
	if read != len(p) {
		return read, io.EOF
	}
	return read, nil
}
