package debpkg

import (
	"archive/tar"
	"bytes"
	"fmt"
	"testing"

	"github.com/ulikunitz/xz"
)

// pack builds a package holding one library, a link to it and a file from
// another folder.
func pack(t *testing.T) []byte {
	t.Helper()
	var data bytes.Buffer
	z, err := xz.NewWriter(&data)
	if err != nil {
		t.Fatal(err)
	}
	w := tar.NewWriter(z)
	add := func(h tar.Header, body string) {
		h.Size, h.Mode = int64(len(body)), 0o644
		if err := w.WriteHeader(&h); err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(body)); err != nil {
			t.Fatal(err)
		}
	}
	add(tar.Header{Name: "./usr/lib/x86_64-linux-gnu/liba.so.1.2", Typeflag: tar.TypeReg}, "library")
	add(tar.Header{Name: "./usr/lib/x86_64-linux-gnu/liba.so.1", Typeflag: tar.TypeSymlink, Linkname: "liba.so.1.2"}, "")
	add(tar.Header{Name: "./usr/share/doc/a/liba.so.9", Typeflag: tar.TypeReg}, "text")
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	deb := []byte("!<arch>\n")
	member := func(name string, body []byte) {
		deb = append(deb, fmt.Sprintf("%-16s%-12d%-6d%-6d%-8s%-10d`\n", name, 0, 0, 0, "100644", len(body))...)
		deb = append(deb, body...)
		if len(body)%2 == 1 {
			deb = append(deb, '\n')
		}
	}
	member("debian-binary", []byte("2.0"))
	member("data.tar.xz", data.Bytes())
	return deb
}

func TestLibraries(t *testing.T) {
	deb := pack(t)
	got, err := Libraries([][]byte{deb}, []string{"liba.so.1", "liba.so.1.2"})
	if err != nil {
		t.Fatal(err)
	}
	for name, raw := range got {
		if string(raw) != "library" {
			t.Errorf("%s holds %q", name, raw)
		}
	}
	for _, name := range []string{"liba.so.9", "missing.so"} {
		if _, err := Libraries([][]byte{deb}, []string{name}); err == nil {
			t.Errorf("%s was found", name)
		}
	}
	if _, err := Libraries([][]byte{[]byte("not a package")}, nil); err == nil {
		t.Error("a file that is no package was read")
	}
}
