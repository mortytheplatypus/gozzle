package docker

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"reflect"
	"strings"
	"testing"
	"testing/iotest"
)

func frame(stream byte, payload string) []byte {

	b := make([]byte, 8, 8+len(payload))
	b[0] = stream
	binary.BigEndian.PutUint32(b[4:], uint32(len(payload)))
	return append(b, payload...)
}

func collect(t *testing.T, r io.Reader, tty bool) ([]Line, error) {

	t.Helper()
	var got []Line
	err := ReadLines(r, tty, func(l Line) error {
		got = append(got, l)
		return nil
	})
	return got, err
}

func TestReadLinesMultiplexed(t *testing.T) {

	in := append(frame(1, "2026-12-22T04:30:01.1Z out 1\n"), frame(2, "2026-12-22T04:30:01.2Z err 1\n")...)
	want := []Line{
		{Stream: "stdout", Time: "2026-12-22T04:30:01.1Z", Message: "out 1"},
		{Stream: "stderr", Time: "2026-12-22T04:30:01.2Z", Message: "err 1"},
	}

	for name, r := range map[string]io.Reader{
		"whole":       bytes.NewReader(in),
		"one byte at": iotest.OneByteReader(bytes.NewReader(in)),
	} {
		t.Run(name, func(t *testing.T) {
			got, err := collect(t, r, false)
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("got %+v, want %+v", got, want)
			}
		})
	}
}

func TestReadLinesFrameWithTwoLinesAndEmptyFrame(t *testing.T) {

	in := append(frame(1, "t1 a\nt2 b\n"), frame(1, "")...)

	got, err := collect(t, bytes.NewReader(in), false)
	if err != nil {
		t.Fatal(err)
	}

	want := []Line{{Stream: "stdout", Time: "t1", Message: "a"}, {Stream: "stdout", Time: "t2", Message: "b"}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v, want %+v", got, want)
	}
}

func TestReadLinesSystemErrAndUnknownStream(t *testing.T) {

	in := append(frame(3, "t1 boom\n"), frame(9, "t2 odd\n")...)

	got, err := collect(t, bytes.NewReader(in), false)
	if err != nil {
		t.Fatal(err)
	}
	if got[0].Stream != "systemerr" || got[1].Stream != "unknown" {
		t.Fatalf("got %+v", got)
	}
}

func TestReadLinesTTY(t *testing.T) {

	in := "t1 hello world\r\nt2 bye\r\n"

	got, err := collect(t, strings.NewReader(in), true)
	if err != nil {
		t.Fatal(err)
	}

	want := []Line{{Stream: "stdout", Time: "t1", Message: "hello world"}, {Stream: "stdout", Time: "t2", Message: "bye"}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v, want %+v", got, want)
	}
}

func TestReadLinesTruncated(t *testing.T) {

	full := frame(1, "t1 hello\n")

	for name, in := range map[string][]byte{
		"header":  full[:5],
		"payload": full[:12],
	} {
		t.Run(name, func(t *testing.T) {
			_, err := collect(t, bytes.NewReader(in), false)
			if !errors.Is(err, io.ErrUnexpectedEOF) {
				t.Fatalf("err = %v, want io.ErrUnexpectedEOF", err)
			}
		})
	}
}

func TestReadLinesFrameTooLarge(t *testing.T) {

	header := make([]byte, 8)
	header[0] = 1
	binary.BigEndian.PutUint32(header[4:], maxLineBytes+1)

	_, err := collect(t, bytes.NewReader(header), false)
	if !errors.Is(err, ErrFrameTooLarge) {
		t.Fatalf("err = %v, want ErrFrameTooLarge", err)
	}
}

func TestReadLinesStopsOnEmitError(t *testing.T) {

	in := append(frame(1, "t1 a\n"), frame(1, "t2 b\n")...)
	stop := errors.New("stop")
	calls := 0

	err := ReadLines(bytes.NewReader(in), false, func(Line) error {
		calls++
		return stop
	})
	if !errors.Is(err, stop) || calls != 1 {
		t.Fatalf("err = %v, calls = %d", err, calls)
	}
}
