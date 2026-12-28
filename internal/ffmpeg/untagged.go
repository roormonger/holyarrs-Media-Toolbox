package ffmpeg

// ffprobe says "eng" for a Matroska track that names no language, because that
// is the format's default, and HolyArrs reads it the same way. The default
// stands unless the name of the file, or of its folder, says another language.
// Then the file is read here to find the tracks that name none, so that they are
// not taken for English, or written back as English.
// Adapted from Media Tidy's mkv package.

import (
	"bufio"
	"io"
	"os"

	"github.com/roormonger/holyarrs-Media-Toolbox/internal/lang"
)

const (
	idEBML        = 0x1A45DFA3
	idSegment     = 0x18538067
	idSeekHead    = 0x114D9B74
	idSeek        = 0x4DBB
	idSeekID      = 0x53AB
	idSeekPos     = 0x53AC
	idTracks      = 0x1654AE6B
	idCluster     = 0x1F43B675
	idTrackEntry  = 0xAE
	idTrackType   = 0x83
	idLanguage    = 0x22B59C
	idLanguageTag = 0x22B59D // BCP 47
	maxElement    = 16 << 20
)

// untagged says, for each track of a type in the file's order, whether it names
// no language. The types are ffprobe's names. It is nil when the file could not
// be read this way.
func untagged(path string) map[string][]bool {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	data := tracksElement(f)
	if data == nil {
		return nil
	}
	out := map[string][]bool{}
	for _, entry := range children(data) {
		if entry.id != idTrackEntry {
			continue
		}
		kind, none := "", true
		for _, k := range children(entry.data) {
			switch k.id {
			case idTrackType:
				kind = map[uint64]string{1: "video", 2: "audio", 17: "subtitle"}[beUint(k.data)]
			case idLanguage, idLanguageTag:
				none = false
			}
		}
		if kind != "" {
			out[kind] = append(out[kind], none)
		}
	}
	return out
}

// markUntagged clears the language ffprobe assumed for tracks that have none.
func markUntagged(info *Info, path string) {
	if !lang.NamedForeign(path) {
		return
	}
	found := untagged(path)
	seen := map[string]int{}
	for k := range info.Streams {
		s := &info.Streams[k]
		if s.CoverArt {
			continue
		}
		n := seen[s.Type]
		seen[s.Type]++
		if n < len(found[s.Type]) && found[s.Type][n] && s.Lang == "eng" {
			s.Lang, s.Untagged = "", true
		}
	}
}

// tracksElement finds the Tracks element: among those before the media, or
// where the seek index says it is.
func tracksElement(f io.ReadSeeker) []byte {
	id, size, ok := header(f)
	if !ok || id != idEBML || size < 0 || size > maxElement {
		return nil
	}
	if _, err := f.Seek(size, io.SeekCurrent); err != nil {
		return nil
	}
	if id, _, ok = header(f); !ok || id != idSegment {
		return nil
	}
	start, err := f.Seek(0, io.SeekCurrent)
	if err != nil {
		return nil
	}
	sought := int64(-1)
	for range 1000 {
		id, size, ok = header(f)
		switch {
		case !ok || id == idCluster || size < 0:
			return atSeek(f, start, sought)
		case id == idTracks:
			return body(f, size)
		case id == idSeekHead:
			for _, seek := range children(body(f, size)) {
				var what, at uint64
				for _, k := range children(seek.data) {
					switch k.id {
					case idSeekID:
						what = beUint(k.data)
					case idSeekPos:
						at = beUint(k.data)
					}
				}
				if seek.id == idSeek && what == idTracks {
					sought = int64(at)
				}
			}
		default:
			if _, err := f.Seek(size, io.SeekCurrent); err != nil {
				return nil
			}
		}
	}
	return nil
}

func atSeek(f io.ReadSeeker, start, at int64) []byte {
	if at < 0 {
		return nil
	}
	if _, err := f.Seek(start+at, io.SeekStart); err != nil {
		return nil
	}
	if id, size, ok := header(f); ok && id == idTracks {
		return body(f, size)
	}
	return nil
}

func body(f io.Reader, size int64) []byte {
	if size < 0 || size > maxElement {
		return nil
	}
	b := make([]byte, size)
	if _, err := io.ReadFull(f, b); err != nil {
		return nil
	}
	return b
}

// header reads an element's id and size from the file, leaving it at the body.
// The size is -1 when the element does not say it.
func header(f io.ReadSeeker) (id uint64, size int64, ok bool) {
	at, err := f.Seek(0, io.SeekCurrent)
	if err != nil {
		return 0, 0, false
	}
	b, _ := bufio.NewReaderSize(f, 16).Peek(12)
	id, size, n := split(b)
	if n == 0 {
		return 0, 0, false
	}
	_, err = f.Seek(at+int64(n), io.SeekStart)
	return id, size, err == nil
}

// split reads the id and size at the start of b; n is their length, 0 if bad.
func split(b []byte) (id uint64, size int64, n int) {
	width := func(first byte) int {
		for w := 1; w <= 8; w++ {
			if first&(0x80>>(w-1)) != 0 {
				return w
			}
		}
		return 0
	}
	if len(b) == 0 {
		return 0, 0, 0
	}
	iw := width(b[0])
	if iw == 0 || iw > 4 || len(b) <= iw {
		return 0, 0, 0
	}
	sw := width(b[iw])
	if sw == 0 || len(b) < iw+sw {
		return 0, 0, 0
	}
	v := uint64(b[iw]) & (0xFF >> sw)
	for _, c := range b[iw+1 : iw+sw] {
		v = v<<8 | uint64(c)
	}
	size = int64(v)
	if v == 1<<(7*sw)-1 {
		size = -1
	}
	return beUint(b[:iw]), size, iw + sw
}

type element struct {
	id   uint64
	data []byte
}

func children(b []byte) []element {
	var out []element
	for len(b) > 0 {
		id, size, n := split(b)
		if n == 0 || size < 0 || size > int64(len(b)-n) {
			break
		}
		out = append(out, element{id, b[n : n+int(size)]})
		b = b[n+int(size):]
	}
	return out
}

func beUint(b []byte) uint64 {
	var v uint64
	for _, c := range b {
		v = v<<8 | uint64(c)
	}
	return v
}
