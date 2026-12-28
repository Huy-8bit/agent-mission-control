package extract

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
)

func read(t *testing.T, name string) ([]byte, string, error) {
	t.Helper()
	b, err := os.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	var out strings.Builder
	err = OfficeTo(context.Background(), bytes.NewReader(b), int64(len(b)), &out)
	return b, out.String(), err
}

func TestOfficeTo(t *testing.T) {
	old := memTexts
	memTexts = 100 // the shared strings go to the disk
	t.Cleanup(func() { memTexts = old })
	var shared, cells strings.Builder
	for i := range 500 {
		fmt.Fprintf(&shared, "<si><t>text %d</t></si>", i)
		fmt.Fprintf(&cells, `<row><c r="A%d" t="s"><v>%d</v></c><c t="s"><v>%d</v></c></row>`, i+1, i, 499-i)
	}
	sheet := file(t, map[string]string{
		"xl/workbook.xml":            `<workbook xmlns:r="r"><sheets><sheet name="Plan" sheetId="1" r:id="rId1"/></sheets></workbook>`,
		"xl/_rels/workbook.xml.rels": `<Relationships><Relationship Id="rId1" Target="worksheets/sheet1.xml"/></Relationships>`,
		"xl/sharedStrings.xml":       "<sst>" + shared.String() + "</sst>", "xl/worksheets/sheet1.xml": "<worksheet><sheetData>" + cells.String() + "</sheetData></worksheet>"})
	doc := file(t, map[string]string{"word/document.xml": "<d><p/><p><t> a</t></p><p/><p><t>b </t></p><p/></d>"})
	for _, f := range []string{sheet, doc} {
		want, _, err := Office(f)
		if err != nil {
			t.Fatal(err)
		}
		if _, got, err := read(t, f); got != want || err != nil || !strings.Contains(got, "b") && !strings.Contains(got, "text 499\ttext 0") {
			t.Errorf("%v\n%q, want\n%q", err, got, want)
		}
	}
	// More than Office returns.
	long := file(t, map[string]string{"word/document.xml": "<d>" + strings.Repeat("<p><t>0123456789</t></p>", MaxText/8) + "</d>"})
	if _, got, err := read(t, long); err != nil || len(got) != MaxText/8*11-1 {
		t.Errorf("%d %v", len(got), err)
	}
}

func TestOfficeToRefuses(t *testing.T) {
	entry, ratio := maxEntry, maxRatio
	t.Cleanup(func() { maxEntry, maxRatio = entry, ratio })
	maxEntry = 1 << 20
	for name, text := range map[string]string{"ratio": "<d>" + strings.Repeat("<p><t>a</t></p>", 1<<20) + "</d>", "depth": strings.Repeat("<a>", maxDepth+1), "broken": "<d><p><t>a</p>"} {
		if _, _, err := read(t, file(t, map[string]string{"word/document.xml": text})); err == nil || errors.Is(err, ErrFormat) {
			t.Errorf("%s: %v", name, err)
		}
	}
	// The parts beside the text have a limit too, for all of them together.
	rest, _, _ := read(t, file(t, map[string]string{"word/document.xml": "<d/>", "word/comments.xml": "<c>" + strings.Repeat("<!--"+strings.Repeat(" ", 1<<10)+"-->", 6<<10) + "</c>"}))
	maxRatio = 2
	if _, err := OfficeRestTo(context.Background(), bytes.NewReader(rest), int64(len(rest)), &strings.Builder{}); !errors.Is(err, ErrLarge) {
		t.Errorf("comments without an end: %v", err)
	}
	maxEntry, maxRatio = 1<<30, ratio
	if _, _, err := read(t, file(t, map[string]string{"word/document.xml": "<d><p><t>" + strings.Repeat("a", maxPiece+1<<20) + "</t></p></d>"})); err == nil {
		t.Error("one text of any size is held in memory")
	}
	if _, _, err := read(t, file(t, map[string]string{"a.txt": "x"})); !errors.Is(err, ErrFormat) {
		t.Errorf("another archive: %v", err)
	}
	ctx, stop := context.WithCancel(context.Background())
	stop()
	b, _, _ := read(t, file(t, map[string]string{"word/document.xml": "<d/>"}))
	if err := OfficeTo(ctx, bytes.NewReader(b), int64(len(b)), &strings.Builder{}); !errors.Is(err, context.Canceled) {
		t.Errorf("stopped: %v", err)
	}
	// A part that is no XML is named, and the others are still read.
	b, _, _ = read(t, file(t, map[string]string{"word/document.xml": "<d/>", "word/comments.xml": "<c><p><t>seen</t></p>", "word/header1.xml": "<h><p><t>head</t></p></h>"}))
	var out strings.Builder
	if all, err := OfficeRestTo(context.Background(), bytes.NewReader(b), int64(len(b)), &out); all || err != nil || !strings.Contains(out.String(), "seen") || !strings.Contains(out.String(), "head") {
		t.Errorf("%v %v %q", all, err, out.String())
	}
}
