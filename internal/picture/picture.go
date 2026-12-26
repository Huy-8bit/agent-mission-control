// Package picture decides which pictures may leave this machine, and takes pictures of
// the pages of the web app. A picture is made anew from its pixels, so nothing that was
// hidden in the file goes along.
package picture

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	"image/png"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

const (
	MaxSize   = 20 << 20 // bytes of a file
	maxPixels = 30_000_000
)

// Pages are the pages of the web app that can be photographed. Only these names go
// to a collector, never an address.
var Pages = []string{"overview", "inbox", "tasks", "activity", "agents", "analytics"}

func IsPage(name string) bool { return slices.Contains(Pages, name) }

// Clean checks that b is a PNG or JPEG picture and writes it again from its pixels.
func Clean(b []byte) (out []byte, ext string, size image.Point, err error) {
	if len(b) > MaxSize {
		return nil, "", size, fmt.Errorf("the picture is larger than %d MB", MaxSize>>20)
	}
	c, format, err := image.DecodeConfig(bytes.NewReader(b))
	if err != nil || format != "png" && format != "jpeg" {
		return nil, "", size, errors.New("this is not a PNG or JPEG picture")
	}
	if c.Width < 1 || c.Height < 1 || c.Width > maxPixels/c.Height {
		return nil, "", size, errors.New("the picture has too many pixels")
	}
	m, _, err := image.Decode(bytes.NewReader(b))
	if err != nil {
		return nil, "", size, errors.New("the picture is damaged")
	}
	var w bytes.Buffer
	if format == "jpeg" {
		ext, err = ".jpg", jpeg.Encode(&w, m, &jpeg.Options{Quality: 92})
	} else {
		ext, err = ".png", png.Encode(&w, m)
	}
	return w.Bytes(), ext, m.Bounds().Size(), err
}

var (
	secretName = regexp.MustCompile(`(?i)^\.|\.env|token|credential|secret|passw|private.?key|id_(?:rsa|dsa|ecdsa|ed25519)|m[aậ]t.?kh[aẩ]u|\.(?:pem|key|p12|pfx|jks|keystore|kdbx)$`)
	secretDirs = []string{".ssh", ".aws", ".gnupg", ".kube", ".docker", ".git"}
)

// CheckPath refuses a path that does not look like a picture, or like one of a secret.
// The caller resolves links and checks the folder.
func CheckPath(path string) error {
	name := filepath.Base(path)
	if secretName.MatchString(name) {
		return fmt.Errorf("%s is not sent: its name looks like a secret or a hidden file", name)
	}
	for _, d := range strings.Split(filepath.ToSlash(filepath.Dir(path)), "/") {
		if slices.Contains(secretDirs, strings.ToLower(d)) {
			return fmt.Errorf("%s is not sent: the folder %s can hold secrets", name, d)
		}
	}
	switch strings.ToLower(filepath.Ext(name)) {
	case ".png", ".jpg", ".jpeg":
		return nil
	}
	return fmt.Errorf("%s is not sent: only PNG and JPEG pictures are", name)
}
