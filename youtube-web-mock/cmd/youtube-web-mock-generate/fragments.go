package main

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"slices"
)

const (
	mp4TypeBytes = 4
	mp4BoxHeader = 4 + mp4TypeBytes
	// Into a box: a full box's fields, then tfdt's 64-bit time (version 1, as
	// FFmpeg writes it), trun's data offset after its sample count, and a
	// version 1 sidx's first reference.
	fullBoxHeader     = mp4BoxHeader + 4
	trunDataOffset    = fullBoxHeader + 4
	sidxReference     = fullBoxHeader + 28
	dashAudio         = "dash-range/1080/manifest-stream1.mp4"
	dashAudioSample   = 1024
	dashAudioHalfASec = 24000
	dashAudioMiddle   = 2
	dashAudioSegments = 3
)

// audioShapes are the DASH audio as YouTube's packager may also write it.
// Fragments are numbered from 1.
var audioShapes = []struct {
	path, change string
	shape        func(number int, moof []byte) []byte
	// trailing is how many zero bytes follow the last box.
	trailing int
}{
	{
		path:   "audio/rounded-fragment-times.mp4",
		change: "its second fragment's time rounded up a tick, where the samples before it end a tick earlier",
		shape:  fragmentLater(dashAudioMiddle, 1),
	},
	{
		path:   "audio/fragment-gap.mp4",
		change: "its third fragment half a second later",
		shape:  fragmentLater(dashAudioSegments, dashAudioHalfASec),
	},
	{
		path:   "audio/fragment-overlap.mp4",
		change: "its second fragment a sample earlier, in the first one's samples",
		shape:  fragmentLater(dashAudioMiddle, -dashAudioSample),
	},
	{
		path:   "audio/unfamiliar-boxes.mp4",
		change: "a sample group in each track fragment and a uuid box after it",
		shape:  func(_ int, moof []byte) []byte { return withBoxes(moof) },
	},
	{
		path:     "audio/trailing-bytes.mp4",
		change:   "a few zero bytes after its last box, fewer than a box's header",
		shape:    func(_ int, moof []byte) []byte { return moof },
		trailing: mp4TypeBytes,
	},
}

// generateAudioShapes rewrites the headers of the DASH audio; its samples and
// its index stay true to them.
func generateAudioShapes(_ context.Context, output string, commands map[string][]string) error {
	root, err := os.OpenRoot(output)
	if err != nil {
		return err
	}
	defer root.Close()
	media, err := root.ReadFile(dashAudio)
	if err != nil {
		return err
	}
	for _, audio := range audioShapes {
		shaped, err := shapeFragments(media, audio.shape)
		if err != nil {
			return fmt.Errorf("shape %s: %w", audio.path, err)
		}
		shaped = append(shaped, make([]byte, audio.trailing)...)
		if err := root.WriteFile(audio.path, shaped, fixtureFileMode); err != nil {
			return err
		}
		commands[audio.path] = []string{"generated from " + dashAudio + ": " + audio.change}
	}
	return nil
}

// shapeFragments passes each moof of media through shape, and has the sidx
// before it count what it grew by.
func shapeFragments(media []byte, shape func(number int, moof []byte) []byte) ([]byte, error) {
	var shaped []byte
	index, number := -1, 0
	for rest := media; len(rest) > 0; {
		if len(rest) < mp4BoxHeader {
			return nil, errors.New("truncated MP4 box")
		}
		size := int(binary.BigEndian.Uint32(rest))
		if size < mp4BoxHeader || size > len(rest) {
			return nil, fmt.Errorf("invalid MP4 box size %d", size)
		}
		box := slices.Clone(rest[:size])
		rest = rest[size:]
		switch string(box[mp4TypeBytes:mp4BoxHeader]) {
		case "sidx":
			index = len(shaped)
		case "moof":
			if index < 0 {
				return nil, errors.New("moof without a sidx")
			}
			number++
			box = shape(number, box)
			add32(shaped[index+sidxReference:], len(box)-size)
			index = -1
		}
		shaped = append(shaped, box...)
	}
	if number != dashAudioSegments {
		return nil, fmt.Errorf("%d fragments, want %d", number, dashAudioSegments)
	}
	return shaped, nil
}

func fragmentLater(fragment, ticks int) func(int, []byte) []byte {
	return func(number int, moof []byte) []byte {
		if number == fragment {
			time := child(moof, "tfdt")[fullBoxHeader:]
			//nolint:gosec // Two seconds in, a time is neither near 0 nor 2^63.
			binary.BigEndian.PutUint64(time, uint64(int64(binary.BigEndian.Uint64(time))+int64(ticks)))
		}
		return moof
	}
}

// withBoxes appends to the moof, whose traf comes last.
func withBoxes(moof []byte) []byte {
	// Version 0, of no samples.
	group := mp4Box("sbgp", []byte("\x00\x00\x00\x00roll\x00\x00\x00\x00"))
	extra := mp4Box("uuid", []byte("youtube-web-mock"))
	grown := len(group) + len(extra)
	add32(moof, grown)
	add32(child(moof, "traf"), len(group))
	add32(child(moof, "trun")[trunDataOffset:], grown)
	return slices.Concat(moof, group, extra)
}

// child is the moof from its box of that type on, which the header of a
// fragment of one track has one of.
func child(moof []byte, kind string) []byte {
	at := bytes.Index(moof, []byte(kind))
	if at < 0 {
		panic(fmt.Sprintf("no %s in a fragment FFmpeg wrote", kind))
	}
	return moof[at-mp4TypeBytes:]
}

func mp4Box(kind string, payload []byte) []byte {
	//nolint:gosec // A few bytes.
	box := binary.BigEndian.AppendUint32(nil, uint32(mp4BoxHeader+len(payload)))
	return append(append(box, kind...), payload...)
}

func add32(field []byte, n int) {
	//nolint:gosec // What a box grew by, a few bytes.
	binary.BigEndian.PutUint32(field, binary.BigEndian.Uint32(field)+uint32(n))
}
