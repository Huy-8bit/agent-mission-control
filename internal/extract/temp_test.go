package extract

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"missioncontrol/internal/disk"
)

// The image of the server has no folder for temporary files of the system.
func TestOfficeToWithoutSystemTemp(t *testing.T) {
	old := memTexts
	memTexts = 10
	t.Cleanup(func() { memTexts = old })
	f := file(t, map[string]string{
		"xl/workbook.xml":            `<workbook xmlns:r="r"><sheets><sheet name="Plan" sheetId="1" r:id="rId1"/></sheets></workbook>`,
		"xl/_rels/workbook.xml.rels": `<Relationships><Relationship Id="rId1" Target="worksheets/sheet1.xml"/></Relationships>`,
		"xl/sharedStrings.xml":       "<sst><si><t>a long first text</t></si><si><t>a long second text</t></si></sst>",
		"xl/worksheets/sheet1.xml":   `<worksheet><sheetData><row><c r="A1" t="s"><v>1</v></c></row></sheetData></worksheet>`})
	data := t.TempDir()
	t.Setenv("TMPDIR", filepath.Join(data, "missing"))
	if _, _, err := read(t, f); !errors.Is(err, ErrDisk) {
		t.Errorf("the test proves nothing: %v", err)
	}
	if err := disk.UseTemp(filepath.Join(data, "tmp")); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = disk.UseTemp("") })
	if _, got, err := read(t, f); err != nil || !strings.Contains(got, "second") {
		t.Errorf("%q %v", got, err)
	}
}
