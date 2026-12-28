package knowledge

import (
	"archive/zip"
	"bytes"
	gocontext "context"
	"errors"
	"hash/crc32"
	"io"

	"missioncontrol/internal/disk"
)

// goneMeanwhile is why a file is not in a package that it was chosen for.
const goneMeanwhile = "it changed or was deleted while it was packed"

func (w *Work) leaves() bool { return w != nil && w.Left != nil }

// aside holds the packed form of one file until it is known to be good: in memory if it is
// small, else in a temporary file.
type aside struct {
	mem bytes.Buffer
	f   *disk.Temp
	n   int64
	err error
}

const asideMem = 1 << 20

func (a *aside) Write(p []byte) (n int, err error) {
	defer func() {
		if a.n += int64(n); err != nil {
			a.err = err
		}
	}()
	if a.f == nil && a.mem.Len()+len(p) <= asideMem {
		return a.mem.Write(p)
	}
	if a.f == nil {
		if a.f, err = disk.CreateTemp(); err != nil {
			return 0, err
		}
		if _, err = a.f.Write(a.mem.Bytes()); err != nil {
			return 0, err
		}
		a.mem = bytes.Buffer{}
	}
	return a.f.Write(p)
}

func (a *aside) reader() io.Reader {
	if a.f != nil {
		return io.NewSectionReader(a.f, 0, a.n)
	}
	return bytes.NewReader(a.mem.Bytes())
}

func (a *aside) close() {
	if a.f != nil {
		a.f.Close()
	}
}

// addWhole is add for a file that another program may change just now. Nothing of a file gets
// into z before all of it was read and found to be what was chosen. why says why it did not.
func addWhole(ctx gocontext.Context, z *zip.Writer, h *zip.FileHeader, rel, want string, r io.Reader, work *Work) (x Inspected, why *Excluded, err error) {
	if _, ok := r.(*packedFile); ok { // nobody changes it
		x, err = add(ctx, z, h, rel, want, r, work)
		return x, nil, err
	}
	var a aside
	defer a.close()
	g, sum := newGentle(&a), crc32.NewIEEE()
	x, err = inspectTo(ctx, io.MultiWriter(g, sum), rel, want, r, work)
	if cerr := g.Close(); err == nil && !x.Bad {
		err = cerr
	}
	switch {
	case ctx.Err() != nil:
		return x, nil, ctx.Err()
	case a.err != nil:
		return x, nil, a.err
	case x.Bad:
		return x, &Excluded{Reason: ReasonSecretContent, Detail: x.Detail}, nil
	case errors.Is(err, ErrUnfinished):
		return x, &Excluded{Reason: ReasonUnsearchable}, nil
	case err != nil:
		return x, &Excluded{Reason: ReasonUnreadable, Detail: goneMeanwhile}, nil
	}
	raw := &zip.FileHeader{Name: h.Name, Method: zip.Deflate, CRC32: sum.Sum32(), CompressedSize64: uint64(a.n), UncompressedSize64: uint64(x.Bytes)}
	raw.SetModTime(h.Modified) // CreateRaw takes the header as it is
	if !ascii(h.Name) {
		raw.Flags = 0x800 // the name is UTF-8
	}
	to, err := z.CreateRaw(raw)
	if err == nil {
		_, err = io.Copy(to, reading{ctx, a.reader()})
	}
	return x, nil, err
}
