package plugin

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"unicode/utf8"
)

const maxDepth = 32

// node is a JSON value that keeps the order of the names. Unlike the standard decoder it
// refuses a name that is there twice and never matches a name in another case, so that
// this program reads the same as others do.
type node struct {
	kind byte // '{', '[', 's', 'n', 'b' or '0' for null
	keys []string
	obj  map[string]*node
	arr  []*node
	str  string
	num  float64
	yes  bool
}

func parseJSON(b []byte) (*node, error) {
	if !utf8.Valid(b) {
		return nil, errors.New("the file is not UTF-8")
	}
	d := json.NewDecoder(bytes.NewReader(b))
	n, err := readNode(d, 0)
	if err == nil {
		if _, end := d.Token(); end != io.EOF {
			err = errors.New("there is more after the end of the JSON value")
		}
	}
	if err == nil {
		return n, nil
	}
	if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
		err = errors.New("the JSON ends too early")
	}
	at := min(int(d.InputOffset()), len(b))
	return nil, fmt.Errorf("line %d: %w", 1+bytes.Count(b[:at], []byte("\n")), err)
}

func readNode(d *json.Decoder, depth int) (*node, error) {
	if depth > maxDepth {
		return nil, errors.New("the JSON is nested too deeply")
	}
	t, err := d.Token()
	if err != nil {
		return nil, err
	}
	switch v := t.(type) {
	case string:
		return &node{kind: 's', str: v}, nil
	case float64:
		return &node{kind: 'n', num: v}, nil
	case bool:
		return &node{kind: 'b', yes: v}, nil
	case nil:
		return &node{kind: '0'}, nil
	case json.Delim:
		n := &node{kind: byte(v), obj: map[string]*node{}}
		for d.More() {
			if v == '[' {
				x, err := readNode(d, depth+1)
				if err != nil {
					return nil, err
				}
				n.arr = append(n.arr, x)
				continue
			}
			k, err := d.Token()
			if err != nil {
				return nil, err
			}
			name, _ := k.(string)
			if n.obj[name] != nil {
				return nil, fmt.Errorf("the name %.80q is there twice", name)
			}
			x, err := readNode(d, depth+1)
			if err != nil {
				return nil, err
			}
			n.keys, n.obj[name] = append(n.keys, name), x
		}
		_, err := d.Token()
		return n, err
	}
	return nil, errors.New("unknown JSON")
}
