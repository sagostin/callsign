// Package audio turns whatever people upload into what FreeSWITCH plays: a
// mono 16-bit WAV at the rates calls use.
package audio

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	log "github.com/sirupsen/logrus"
)

// Command is the ffmpeg to run (FFMPEG_PATH).
var Command = "ffmpeg"

const (
	// VoiceRate is what recordings are kept at. FreeSWITCH brings it down
	// for narrower calls.
	VoiceRate = 16000
	// MaxLength is the longest audio taken.
	MaxLength = time.Hour
	timeLimit = 3 * time.Minute
)

// CallRates are the rates hold music is kept at: ordinary and HD calls. A
// music stream doesn't change its rate well, so it gets a file for each.
var CallRates = []int{8000, 16000}

// Errors worth showing to whoever uploaded the file.
var (
	ErrNotAudio = errors.New("This file has no audio we can read. MP3, M4A, WAV, OGG and FLAC all work")
	ErrEmpty    = errors.New("This file is silent or too short to use")
	ErrTooLong  = errors.New("This file is longer than an hour")
	ErrNoTool   = errors.New("Audio can't be converted: ffmpeg isn't installed on the API server")
	ErrTooSlow  = errors.New("Converting this file took too long")
)

// Shown says whether err is one to show as it is.
func Shown(err error) bool {
	for _, e := range []error{ErrNotAudio, ErrEmpty, ErrTooLong, ErrNoTool, ErrTooSlow} {
		if errors.Is(err, e) {
			return true
		}
	}
	return false
}

// Out is a file to write. Its extension picks the format.
type Out struct {
	Path string
	Rate int
}

// readers are the formats taken. Playlists and other files that name more
// files aren't, so an upload can't have the server read something else.
const readers = "wav,w64,mp3,ogg,flac,mov,matroska,aac,aiff,asf,amr,caf,au"

// Two conversions at once are enough to keep up, and leave the processor to
// the calls.
var slots = make(chan struct{}, 2)

// Convert writes src as each of outs, or none of them, and returns its
// length in seconds. A file already at an out's path keeps playing until
// the new one is complete.
func Convert(ctx context.Context, src string, outs ...Out) (float64, error) {
	ctx, cancel := context.WithTimeout(ctx, timeLimit)
	defer cancel()
	select {
	case slots <- struct{}{}:
		defer func() { <-slots }()
	case <-ctx.Done():
		return 0, ErrTooSlow
	}

	args := []string{"-nostdin", "-v", "error", "-y", "-threads", "1",
		"-protocol_whitelist", "file", "-format_whitelist", readers, "-i", src}
	tmps := make([]string, len(outs))
	defer func() {
		for _, t := range tmps {
			os.Remove(t)
		}
	}()
	// The length is read from a WAV of our own making.
	probe, err := os.CreateTemp("", "callsign-audio-*.wav")
	if err != nil {
		return 0, err
	}
	probe.Close()
	defer os.Remove(probe.Name())
	add := func(path string, rate int, wav bool) {
		args = append(args, "-map", "0:a:0", "-map_metadata", "-1", "-t", strconv.Itoa(int(MaxLength.Seconds())+1),
			"-ac", "1", "-ar", strconv.Itoa(rate), "-bitexact")
		if wav {
			args = append(args, "-c:a", "pcm_s16le")
		}
		args = append(args, path)
	}
	add(probe.Name(), 8000, true)
	for i, o := range outs {
		if err := os.MkdirAll(filepath.Dir(o.Path), 0o755); err != nil {
			return 0, err
		}
		tmps[i] = filepath.Join(filepath.Dir(o.Path), fmt.Sprintf(".new-%d-%s", time.Now().UnixNano(), filepath.Base(o.Path)))
		add(tmps[i], o.Rate, strings.EqualFold(filepath.Ext(o.Path), ".wav"))
	}
	out, err := exec.CommandContext(ctx, Command, args...).CombinedOutput()
	switch {
	case errors.Is(err, exec.ErrNotFound), errors.Is(err, os.ErrNotExist):
		return 0, ErrNoTool
	case ctx.Err() != nil:
		return 0, ErrTooSlow
	case err != nil:
		log.WithField("ffmpeg", tail(out)).Info("An uploaded file couldn't be read as audio")
		if strings.Contains(string(out), "No space left") {
			return 0, errors.New("the server's disk is full")
		}
		return 0, ErrNotAudio
	}
	secs := Seconds(probe.Name())
	if secs > MaxLength.Seconds() {
		return 0, ErrTooLong
	}
	if secs < 0.1 {
		return 0, ErrEmpty
	}
	for i, o := range outs {
		if err := os.Chmod(tmps[i], 0o644); err != nil {
			return 0, err
		}
		if err := os.Rename(tmps[i], o.Path); err != nil {
			return 0, err
		}
	}
	return secs, nil
}

func tail(b []byte) string {
	s := strings.TrimSpace(string(b))
	if len(s) > 300 {
		s = s[len(s)-300:]
	}
	return s
}

// Seconds is how long a WAV file plays, 0 when that can't be told (other
// formats don't say without reading them through).
func Seconds(path string) float64 {
	f, err := os.Open(path)
	if err != nil {
		return 0
	}
	defer f.Close()
	var h [12]byte
	if _, err := io.ReadFull(f, h[:]); err != nil || string(h[:4]) != "RIFF" || string(h[8:]) != "WAVE" {
		return 0
	}
	perSecond := uint32(0)
	for {
		var c [8]byte
		if _, err := io.ReadFull(f, c[:]); err != nil {
			return 0
		}
		size := binary.LittleEndian.Uint32(c[4:])
		switch string(c[:4]) {
		case "fmt ":
			var fm [16]byte
			if size < 16 {
				return 0
			}
			if _, err := io.ReadFull(f, fm[:]); err != nil {
				return 0
			}
			perSecond = binary.LittleEndian.Uint32(fm[8:])
			size -= 16
		case "data":
			if perSecond == 0 {
				return 0
			}
			// A file cut short, or written as a stream, says a size it
			// doesn't have.
			if st, err := f.Stat(); err == nil {
				if at, err := f.Seek(0, io.SeekCurrent); err == nil && int64(size) > st.Size()-at {
					size = uint32(max(st.Size()-at, 0))
				}
			}
			return float64(size) / float64(perSecond)
		}
		if _, err := f.Seek(int64(size)+int64(size&1), io.SeekCurrent); err != nil {
			return 0
		}
	}
}
