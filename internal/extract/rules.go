package extract

import "embed"

//go:embed extract.go hidden.go stream.go
var source embed.FS

// Rules is the source of everything that decides which text comes out of a document. Whoever
// keeps such a text, or a result that rests on it, keeps a hash of this too.
var Rules = func() string {
	out := ""
	for _, name := range []string{"extract.go", "hidden.go", "stream.go"} {
		b, err := source.ReadFile(name)
		if err != nil {
			panic(err)
		}
		out += string(b)
	}
	return out
}()
