package plugin

import (
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"maps"
	"slices"

	"golang.org/x/text/unicode/norm"
)

// File is one file of a plugin.
type File struct {
	Path string // relative, with forward slashes
	Exec bool
	Data []byte
}

// Digest is the same for the same files, wherever they came from. Times, owners and empty
// folders do not count.
func Digest(files []File) string {
	list := slices.Clone(files)
	for i := range list {
		list[i].Path = norm.NFC.String(list[i].Path) // some systems store names decomposed
	}
	slices.SortFunc(list, func(a, b File) int { return cmp.Compare(a.Path, b.Path) })
	h := sha256.New()
	h.Write([]byte("amc-plugin-v1\n"))
	for _, f := range list {
		x := "-"
		if f.Exec {
			x = "x"
		}
		sum := sha256.Sum256(f.Data)
		fmt.Fprintf(h, "%s\x00%s\x00%d\x00%x\n", f.Path, x, len(f.Data), sum)
	}
	return hex.EncodeToString(h.Sum(nil))
}

// ConfigHash is the same for the same values: the order of the names, the kind of a Go
// number and names without a value (null) do not count.
func ConfigHash(config map[string]any) (string, error) {
	flat := map[string]any{}
	for k, v := range config {
		if v == nil {
			continue
		}
		c, ok := scalar(v)
		if !ok {
			return "", fmt.Errorf("the value of %.80q is no text, number or boolean", k)
		}
		flat[k] = c
	}
	b, err := json.Marshal(flat) // sorts the names
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(append([]byte("amc-plugin-config-v1\n"), b...))
	return hex.EncodeToString(sum[:]), nil
}

func sortedKeys[V any](m map[string]V) []string { return slices.Sorted(maps.Keys(m)) }

func sortedSet(l []string) []string {
	out := append([]string{}, l...)
	slices.Sort(out)
	return slices.Compact(out)
}
