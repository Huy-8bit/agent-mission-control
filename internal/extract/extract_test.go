package extract

import (
	"archive/zip"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func file(t *testing.T, parts map[string]string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "x")
	f, err := os.Create(p)
	if err != nil {
		t.Fatal(err)
	}
	z := zip.NewWriter(f)
	for n, s := range parts {
		w, err := z.Create(n)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = io.WriteString(w, s)
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	_ = f.Close()
	return p
}

func TestOffice(t *testing.T) {
	sheet := file(t, map[string]string{
		"xl/workbook.xml":            `<workbook xmlns:r="r"><sheets><sheet name="Plan" sheetId="1" r:id="rId1"/></sheets></workbook>`,
		"xl/_rels/workbook.xml.rels": `<Relationships><Relationship Id="rId1" Target="worksheets/sheet1.xml"/></Relationships>`,
		"xl/sharedStrings.xml":       `<sst><si><t>Name</t></si><si><r><t>Ho</t></r><r><t>urs</t></r></si></sst>`,
		"xl/worksheets/sheet1.xml":   `<worksheet><sheetData><row><c r="A1" t="s"><v>0</v></c><c r="C1" t="s"><v>1</v></c></row><row><c r="A2" t="inlineStr"><is><t>An</t></is></c><c r="C2"><v>7.5</v></c></row></sheetData></worksheet>`,
	})
	slides := file(t, map[string]string{"ppt/presentation.xml": `<p/>`,
		"ppt/slides/slide10.xml": `<s><p><t>Ten</t></p></s>`, "ppt/slides/slide2.xml": `<s><p><t>Two</t></p></s>`})
	for f, want := range map[string]string{sheet: "## Plan\n\nName\t\tHours\nAn\t\t7.5", slides: "## Slide 1\n\nTwo\n\n## Slide 2\n\nTen"} {
		if got, cut, err := Office(f); got != want || cut || err != nil {
			t.Errorf("%q %v %v, want %q", got, cut, err, want)
		}
	}
	if Kind(file(t, map[string]string{"a.txt": "x"})) != "" {
		t.Error("an archive is not a document")
	}
}

func TestOfficeLimits(t *testing.T) {
	text, entry := MaxText, maxEntry
	t.Cleanup(func() { MaxText, maxEntry = text, entry })
	MaxText, maxEntry = 1000, 100_000
	// more text than is kept; and a small archive that unpacks to too much
	if got, cut, err := Office(file(t, map[string]string{"word/document.xml": `<d><p><t>` + strings.Repeat("a</t><t>", 3000) + `</t></p></d>`})); err != nil || !cut || len(got) > MaxText {
		t.Errorf("%d %v %v", len(got), cut, err)
	}
	if _, _, err := Office(file(t, map[string]string{"word/document.xml": `<d><p>` + strings.Repeat(" ", int(maxEntry)+1) + `</p></d>`})); err == nil {
		t.Error("a document that unpacks to more than the limit was read")
	}
	// Entities from outside are not read.
	if got, _, err := Office(file(t, map[string]string{"word/document.xml": `<!DOCTYPE d [<!ENTITY x SYSTEM "file:///etc/passwd">]><d><p><t>&x;</t></p></d>`})); err == nil {
		t.Errorf("an external entity gave %q", got)
	}
}
