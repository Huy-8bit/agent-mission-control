package plugin

import (
	"archive/zip"
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"strings"
)

const (
	maxEntries = 2 * MaxFiles // folders are entries too
	maxRatio   = 200
	ratioFrom  = 1 << 20 // small files may shrink more
)

// ReadZip reads and checks a plugin in a zip. Every problem is an issue of the result.
func ReadZip(b []byte) *Bundle {
	c := newCollector()
	if len(b) > MaxZip {
		c.issue(TooLarge, "", "The zip is larger than %d MB. Leave out what the plugin does not need.", MaxZip>>20)
		return &Bundle{Issues: c.issues}
	}
	n, readable := countEntries(b)
	if n > maxEntries {
		c.many()
		return &Bundle{Issues: c.issues}
	}
	z, err := zip.NewReader(bytes.NewReader(b), int64(len(b)))
	if !readable || err != nil && !errors.Is(err, zip.ErrInsecurePath) { // the paths are checked below
		c.issue(NotAZip, "", "This is not a readable zip file. Pack the folder of the plugin again as a normal zip.")
		return &Bundle{Issues: c.issues}
	}
	var list []*zip.File
	var names []string
	for _, f := range z.File {
		name, dir := strings.CutSuffix(f.Name, "/")
		if !c.clean(name) || c.skip(name) {
			continue
		}
		mode := f.Mode()
		switch {
		case f.Flags&(0x1|0x40|0x2000) != 0:
			c.issue(Encrypted, name, "This is encrypted. Pack the plugin without a password.")
			continue
		case dir != mode.IsDir() || !dir && !mode.IsRegular():
			c.issue(Link, name, "This is a link or another special file. Put the file itself into the plugin.")
			continue
		case f.Method != zip.Store && f.Method != zip.Deflate || dir && f.UncompressedSize64 != 0:
			c.issue(NotAZip, name, "This cannot be unpacked. Pack the plugin again as a normal zip.")
			continue
		}
		if !c.add(name, !dir) || dir {
			continue
		}
		size := f.UncompressedSize64
		if size > MaxTotal { // also what does not fit into an int64
			size = MaxTotal + 1
		}
		c.size(int64(size))
		if size > ratioFrom && size/maxRatio > f.CompressedSize64 {
			c.issue(ZipBomb, name, "This unpacks to far more than its size in the zip. Leave it out.")
		}
		if list, names = append(list, f), append(names, name); len(list) > MaxFiles {
			c.many()
			break
		}
	}
	bad := c.tooMany || c.total > MaxTotal
	for _, i := range c.issues {
		bad = bad || i.Code == ZipBomb
	}
	for i, f := range list {
		x := File{Path: names[i], Exec: f.Mode().Perm()&0o111 != 0}
		if !bad {
			var why string
			if x.Data, why = unpackEntry(f); why != "" {
				code := NotAZip
				if why == larger {
					code = ZipBomb
				}
				c.issue(code, x.Path, "%s Pack the plugin again as a normal zip.", why)
			}
		}
		c.files = append(c.files, x)
	}
	return c.finish(true)
}

const larger = "This is larger than the zip says."

// unpackEntry does not believe the size that the entry declares.
func unpackEntry(f *zip.File) (b []byte, why string) {
	r, err := f.Open()
	if err != nil {
		return nil, "This is damaged."
	}
	defer r.Close()
	b, err = io.ReadAll(io.LimitReader(r, int64(f.UncompressedSize64)+1))
	switch {
	case uint64(len(b)) > f.UncompressedSize64, errors.Is(err, zip.ErrFormat): // how the library says the same
		return nil, larger
	case err != nil || uint64(len(b)) != f.UncompressedSize64:
		return nil, "This is damaged."
	}
	return b, ""
}

// countEntries walks the directory of the zip without keeping it, because the reader of the
// library keeps every entry before anyone can count them. The format for very large
// archives is not needed for a plugin and is refused.
func countEntries(b []byte) (n int, ok bool) {
	end := -1
	for i := len(b) - 22; i >= 0 && i >= len(b)-22-65535; i-- {
		if binary.LittleEndian.Uint32(b[i:]) == 0x06054b50 && i+22+int(binary.LittleEndian.Uint16(b[i+20:])) <= len(b) {
			end = i
			break
		}
	}
	if end < 0 {
		return 0, false
	}
	size, offset := int64(binary.LittleEndian.Uint32(b[end+12:])), int64(binary.LittleEndian.Uint32(b[end+16:]))
	if size == 0xFFFFFFFF || offset == 0xFFFFFFFF || binary.LittleEndian.Uint16(b[end+10:]) == 0xFFFF {
		return 0, false
	}
	for _, at := range []int64{offset, int64(end) - size} {
		k := 0
		for at >= 0 && at+46 <= int64(len(b)) && binary.LittleEndian.Uint32(b[at:]) == 0x02014b50 && k <= maxEntries {
			k++
			h := b[at:]
			at += 46 + int64(binary.LittleEndian.Uint16(h[28:])) + int64(binary.LittleEndian.Uint16(h[30:])) + int64(binary.LittleEndian.Uint16(h[32:]))
		}
		n = max(n, k)
	}
	return n, true
}
