package knowindex

import (
	"encoding/hex"
	"io/fs"
)

// State is what the last refresh found out about one file.
type State int

const (
	Waiting State = iota // not looked at yet, or changed since
	Clean                // all of it was searched for secrets
	Partly               // something in it cannot be searched, as in a PDF or a picture
	Secret
	Failed // the search did not come to its end
)

// Known tells what is known about files without reading them: a verdict counts for the size
// and the time that the file had. SHA256 is there with Clean and Partly, if it is known.
type Known struct{ parts []knownPart }

type knownPart struct {
	real, name string
	cat        *catalog
}

// Known looks at the catalogues of sources as they are now. A source that cannot be opened
// has nothing to tell.
func (x *Index) Known(sources []Source) *Known {
	k := &Known{}
	for _, in := range sources {
		s, err := x.openSource(in.Path)
		if err != nil {
			continue
		}
		s.root.Close()
		k.parts = append(k.parts, knownPart{s.real, s.name, x.catalog(s)})
	}
	return k
}

// Of answers for a file by its full path without links.
func (k *Known) Of(path string, st fs.FileInfo) (state State, sha256 string) {
	for _, p := range k.parts {
		rel, ok := p.name, path == p.real
		if p.name == "" {
			rel, ok = below(path, p.real)
		}
		if !ok {
			continue
		}
		e := p.cat.find(rel)
		if e == nil || !e.same(st) {
			continue
		}
		switch e.Verdict {
		case clean:
			return Clean, hex.EncodeToString(e.Sum)
		case unscanned:
			return Partly, hex.EncodeToString(e.Sum)
		case secret:
			return Secret, ""
		case failed:
			return Failed, ""
		}
	}
	return Waiting, ""
}
