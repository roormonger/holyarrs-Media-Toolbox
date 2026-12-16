// Package debpkg reads files out of Debian package files.
package debpkg

import (
	"archive/tar"
	"bytes"
	"errors"
	"fmt"
	"io"
	"path"
	"strconv"
	"strings"

	"github.com/ulikunitz/xz"
)

// data returns the files part of a package: an ar archive holding a member
// named data.tar.xz.
func data(deb []byte) (io.Reader, error) {
	rest, found := bytes.CutPrefix(deb, []byte("!<arch>\n"))
	for found && len(rest) >= 60 {
		name := strings.TrimRight(string(rest[:16]), " /")
		size, err := strconv.Atoi(strings.TrimSpace(string(rest[48:58])))
		if err != nil || size < 0 || size > len(rest)-60 {
			break
		}
		if name == "data.tar.xz" {
			return xz.NewReader(bytes.NewReader(rest[60 : 60+size]))
		}
		rest = rest[min(60+size+size%2, len(rest)):]
	}
	return nil, errors.New("not a Debian package with a data.tar.xz")
}

// Libraries returns the wanted library files from the packages, by name. A
// wanted name that is a link gets the contents of the file it points to.
func Libraries(packages [][]byte, wanted []string) (map[string][]byte, error) {
	files, links := map[string][]byte{}, map[string]string{}
	for _, deb := range packages {
		from, err := data(deb)
		if err != nil {
			return nil, err
		}
		for t := tar.NewReader(from); ; {
			h, err := t.Next()
			if err == io.EOF {
				break
			}
			if err != nil {
				return nil, err
			}
			// Only the folder for this kind of computer, such as
			// usr/lib/x86_64-linux-gnu.
			if !strings.Contains(h.Name, "-linux-gnu/") {
				continue
			}
			switch name := path.Base(h.Name); h.Typeflag {
			case tar.TypeSymlink:
				links[name] = path.Base(h.Linkname)
			case tar.TypeReg:
				if files[name], err = io.ReadAll(t); err != nil {
					return nil, err
				}
			}
		}
	}
	out := map[string][]byte{}
	for _, name := range wanted {
		raw, ok := files[name]
		if !ok {
			raw, ok = files[links[name]]
		}
		if !ok {
			return nil, fmt.Errorf("%s is not in the packages", name)
		}
		out[name] = raw
	}
	return out, nil
}
