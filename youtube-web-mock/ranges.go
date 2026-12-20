package youtubewebmock

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"strings"
)

const rangeControlBodyLimit = 1 << 10

// rangeFailure interrupts the first download of a media range that starts at
// Start: of any of the context's media, or only of the fixture whose name
// ends in Fixture. A length probe (bytes=0-0) is never interrupted.
type rangeFailure struct {
	Context string `json:"context"`
	Fixture string `json:"fixture,omitempty"`
	Start   int64  `json:"start"`
}

func (server *Server) configureRangeFailure(writer http.ResponseWriter, request *http.Request) {
	var failure rangeFailure
	if err := json.NewDecoder(io.LimitReader(request.Body, rangeControlBodyLimit)).
		Decode(&failure); err != nil || failure.Context == "" ||
		failure.Start < 0 {
		http.Error(writer, "invalid range failure", http.StatusBadRequest)
		return
	}
	server.mu.Lock()
	if server.failedRanges == nil {
		server.failedRanges = make(map[string]rangeFailure)
	}
	server.failedRanges[failure.Context] = failure
	server.mu.Unlock()
	writer.WriteHeader(http.StatusNoContent)
}

// interrupts says whether to interrupt the context's download of fixture
// name's bytes [start, end), once.
func (server *Server) interrupts(context, name string, start, end int64) bool {
	server.mu.Lock()
	defer server.mu.Unlock()
	failure, found := server.failedRanges[context]
	if !found || start != failure.Start || end-start <= 1 || !strings.HasSuffix(name, failure.Fixture) {
		return false
	}
	delete(server.failedRanges, context)
	return true
}

// Media windows release finite real response bytes. Tests can advance their
// client clock after receipt, without sleeping through network-rate windows.
func (server *Server) configureMediaWindow(writer http.ResponseWriter, request *http.Request) {
	var input struct {
		Context string `json:"context"`
		Enabled *bool  `json:"enabled"`
		Bytes   int64  `json:"bytes"`
	}
	if err := json.NewDecoder(io.LimitReader(request.Body, rangeControlBodyLimit)).
		Decode(&input); err != nil || input.Context == "" || input.Bytes < 0 ||
		input.Bytes > 1<<20 {
		http.Error(writer, "invalid media window", http.StatusBadRequest)
		return
	}
	server.mu.Lock()
	defer server.mu.Unlock()
	if server.mediaWindows == nil {
		server.mediaWindows = make(map[string]chan int64)
	}
	if input.Enabled != nil {
		server.setMediaWindow(input.Context, *input.Enabled)
		writer.WriteHeader(http.StatusNoContent)
		return
	}
	window := server.mediaWindows[input.Context]
	if window == nil || input.Bytes <= 0 {
		http.Error(writer, "media window is not enabled", http.StatusBadRequest)
		return
	}
	select {
	case window <- input.Bytes:
	default:
		http.Error(writer, "previous media window has not been consumed", http.StatusConflict)
		return
	}
	writer.WriteHeader(http.StatusNoContent)
}

func (server *Server) copyMediaWindows(
	writer io.Writer,
	file io.Reader,
	remaining int64,
	context string,
) {
	server.mu.Lock()
	window := server.mediaWindows[context]
	server.mu.Unlock()
	for window != nil && remaining > 0 {
		credit, open := <-window
		if !open {
			break
		}
		written, err := io.CopyN(writer, file, min(credit, remaining))
		remaining -= written
		if err != nil {
			return
		}
	}
	_, _ = io.CopyN(writer, file, remaining)
}

// setMediaWindow requires server.mu so closing and publishing a window are atomic.
func (server *Server) setMediaWindow(context string, enabled bool) {
	if window := server.mediaWindows[context]; window != nil {
		close(window)
		delete(server.mediaWindows, context)
	}
	if enabled {
		server.mediaWindows[context] = make(chan int64, 1)
	}
}

// paddedMedia is the media file the context's video serves, and its size:
// an MP4 file followed by a free box of the video's padding, if it has one.
func (server *Server) paddedMedia(file *os.File, name, context string, size int64) (io.ReadSeeker, int64) {
	server.mu.Lock()
	padding := server.mediaPadding[context]
	server.mu.Unlock()
	if padding < mp4BoxHeader || !strings.HasSuffix(name, ".mp4") {
		return file, size
	}
	padded := size + int64(padding)
	return io.NewSectionReader(freeBoxPadded{file, size, padding}, 0, padded), padded
}

// freeBoxPadded reads a file followed by a free box padding bytes long.
type freeBoxPadded struct {
	file    *os.File
	size    int64
	padding uint32
}

func (padded freeBoxPadded) ReadAt(buffer []byte, offset int64) (int, error) {
	read := 0
	if offset < padded.size {
		n, err := padded.file.ReadAt(buffer[:min(int64(len(buffer)), padded.size-offset)], offset)
		read = n
		if err != nil && !errors.Is(err, io.EOF) {
			return read, err
		}
		if read == len(buffer) {
			return read, nil
		}
	}
	// The free box is its header, then zeros.
	header := make([]byte, mp4BoxHeader)
	binary.BigEndian.PutUint32(header, padded.padding)
	copy(header[4:], "free")
	position := offset + int64(read) - padded.size
	end := min(int64(len(buffer)), padded.size+int64(padded.padding)-offset)
	if position < 0 || end < int64(read) {
		return read, io.ErrUnexpectedEOF
	}
	clear(buffer[read:end])
	if position < mp4BoxHeader {
		copy(buffer[read:end], header[position:])
	}
	if end < int64(len(buffer)) {
		return int(end), io.EOF
	}
	return int(end), nil
}
