package docker

import (
	"bufio"
	"encoding/binary"
	"errors"
	"io"
	"strings"
)

const (
	frameHeaderSize = 8
	maxLineBytes    = 1 << 20
)

var ErrFrameTooLarge = errors.New("docker log frame too large")

var streamNames = []string{"stdin", "stdout", "stderr", "systemerr"}

type Line struct {
	Stream  string `json:"stream"`
	Time    string `json:"time"`
	Message string `json:"message"`
}

// ReadLines reads a Docker log stream opened with timestamps=1 and calls emit once per line.
// tty must match the container's Config.Tty: a TTY stream is plain text, any other stream is multiplexed.
// It returns nil when the stream ends cleanly, otherwise the first error from reading or from emit.
func ReadLines(r io.Reader, tty bool, emit func(Line) error) error {

	if tty {
		return readRaw(r, emit)
	}

	for {
		stream, payload, err := readFrame(r)
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}

		if err := emitLines(stream, payload, emit); err != nil {
			return err
		}
	}
}

// reads one frame: an 8-byte header [stream, 0, 0, 0, size as big-endian uint32]
func readFrame(r io.Reader) (stream string, payload []byte, err error) {

	var header [frameHeaderSize]byte
	if _, err := io.ReadFull(r, header[:]); err != nil {
		return "", nil, err
	}

	size := binary.BigEndian.Uint32(header[4:])
	if size > maxLineBytes {
		return "", nil, ErrFrameTooLarge
	}

	payload = make([]byte, size)
	if _, err := io.ReadFull(r, payload); err != nil {
		if errors.Is(err, io.EOF) {
			return "", nil, io.ErrUnexpectedEOF
		}
		return "", nil, err
	}

	return streamName(header[0]), payload, nil
}

// maps a frame header's stream byte to its name, or "unknown".
func streamName(b byte) string {

	if int(b) < len(streamNames) {
		return streamNames[b]
	}

	return "unknown"
}

// emits each non-empty line of a frame's payload.
func emitLines(stream string, payload []byte, emit func(Line) error) error {

	for _, s := range strings.Split(string(payload), "\n") {
		if s == "" {
			continue
		}
		if err := emit(parseLine(stream, s)); err != nil {
			return err
		}
	}

	return nil
}

// reads a TTY stream line by line. A TTY merges stdout and stderr, so every line is stdout.
func readRaw(r io.Reader, emit func(Line) error) error {

	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 64*1024), maxLineBytes)

	for sc.Scan() {
		s := strings.TrimSuffix(sc.Text(), "\r")
		if s == "" {
			continue
		}
		if err := emit(parseLine("stdout", s)); err != nil {
			return err
		}
	}

	return sc.Err()
}

// splits "<RFC3339Nano time> <message>" into a Line.
func parseLine(stream, s string) Line {

	ts, msg, ok := strings.Cut(s, " ")
	if !ok {
		return Line{Stream: stream, Message: s}
	}

	return Line{Stream: stream, Time: ts, Message: msg}
}
