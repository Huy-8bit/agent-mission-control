package knowledge

import (
	"strings"
	"testing"
)

const fakeBlob = "UEsDBBQAAgAIAAAAIQAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"

// Text can be in any part and any attribute of an Office file, not only where Word or Excel
// usually have it.
func TestOfficeScansEveryPart(t *testing.T) {
	t.Parallel()
	const doc, secret = "word/document.xml", "Abc@12345"
	word := func(more ...string) []byte {
		return officeFile(t, append([]string{doc, wordText("hello")}, more...)...)
	}
	body := func(s string) []byte { return officeFile(t, doc, wordHead+s+wordTail) }
	pivot := `<d><cacheFields><cacheField name="User"><sharedItems><s v="admin"/></sharedItems></cacheField><cacheField name="Password"><sharedItems>`
	for name, b := range map[string][]byte{
		"xmlcomment.docx": body(para(run("hello")) + `<!-- Password: ` + secret + ` -->`),
		"procinst.docx":   body(para(run("hello")) + `<?note Password: ` + secret + `?>`),
		"other.docx":      body(para(run("hello")) + `<x:note xmlns:x="x">Password: ` + secret + `</x:note>`),
		"style.docx":      word("word/styles.xml", `<w:styles xmlns:w="w"><w:style><w:name w:val="Password: `+secret+`"/></w:style></w:styles>`),
		"stylename.docx":  word("customXml/styles.xml", `<x>Password: `+secret+`</x>`),
		"theme.pptx":      officeFile(t, "ppt/presentation.xml", "<p/>", "ppt/slides/slide1.xml", wordText("hello"), "ppt/theme/theme1.xml", `<a:theme xmlns:a="a" name="Password: `+secret+`"/>`),
		"author.docx":     body(para(`<w:ins w:id="1" w:author="Password: ` + secret + `">` + run("x") + `</w:ins>`)),
		"caption.docx":    body(`<w:tbl><w:tblPr><w:tblDescription w:val="Password: ` + secret + `"/></w:tblPr></w:tbl>`),
		"attribute.docx":  word("customXml/item1.xml", `<config user="admin" password="`+secret+`"/>`),
		"pair.docx":       word("customXml/item1.xml", `<config><add key="Password" value="Hoa2024x"/></config>`),
		"token.docx":      word("customXml/item1.xml", `<config id="`+fakeGH+`"/>`),
		"slide.docx":      word("ppt/slides/slide1.xml", `<s><p><r><t>Password: `+secret+`</t></r></p></s>`),
		"sheet.docx": word("xl/workbook.xml", `<workbook xmlns:r="r"><sheets><sheet name="S" r:id="r1"/></sheets></workbook>`, "xl/_rels/workbook.xml.rels", `<R><Relationship Id="r1" Target="worksheets/sheet1.xml"/></R>`,
			"xl/worksheets/sheet1.xml", `<w><sheetData><row><c t="inlineStr"><is><t>Password: `+secret+`</t></is></c></row></sheetData></w>`),
		"connection.xlsx": workbook(t, "xl/connections.xml", `<connections><connection id="1" name="Q"><dbPr connection="Provider=SQLOLEDB;Data Source=db1;User ID=app;Password=`+secret+`;" command="SELECT 1"/></connection></connections>`),
		"pivot.xlsx":      workbook(t, "xl/pivotCache/pivotCacheDefinition1.xml", pivot+`<s v="(vault)"/><s v="Hoa@2024"/></sharedItems></cacheField></cacheFields></d>`),
		"records.xlsx": workbook(t, "xl/pivotCache/pivotCacheDefinition1.xml", pivot+`</sharedItems></cacheField></cacheFields></d>`,
			"xl/pivotCache/_rels/pivotCacheDefinition1.xml.rels", `<R><Relationship Id="r1" Target="pivotCacheRecords7.xml"/></R>`,
			"xl/pivotCache/pivotCacheRecords7.xml", `<pivotCacheRecords><r><x v="0"/><s v="Hoa@2024"/></r></pivotCacheRecords>`),
		"scenario.xlsx": workbook(t, "xl/worksheets/sheet1.xml", `<w><sheetData/><scenarios><scenario name="a" comment="Password: `+secret+`"/></scenarios></w>`),
		"constant.xlsx": workbook(t, "xl/workbook.xml", `<workbook xmlns:r="r"><sheets><sheet name="S" r:id="r1"/></sheets><definedNames><definedName name="Password">83719264</definedName></definedNames></workbook>`),
	} {
		d, bad, unscanned := Scan(name, b)
		if !bad {
			t.Errorf("%s was not found, unscanned %v", name, unscanned)
		}
		if strings.Contains(d, "Abc") || strings.Contains(d, "Hoa") {
			t.Errorf("%s: the detail shows the secret: %s", name, d)
		}
	}
	// What cannot be read is said to be so.
	blob := strings.Repeat(fakeBlob, 5)
	for name, b := range map[string][]byte{
		"picture.docx":  word("word/media/image1.png", "\x89PNG"),
		"embedded.docx": word("word/embeddings/oleObject1.bin", "\xd0\xcf"),
		"chunk.docx":    word("word/afchunk.rtf", `{\rtf1 hello}`),
		"broken.docx":   word("word/comments.xml", `<w:x><w:p>`),
		"charset.docx":  word("word/comments.xml", `<?xml version="1.0" encoding="windows-1258"?><x>a</x>`),
		"query.xlsx":    workbook(t, "customXml/item1.xml", `<DataMashup>`+blob+`</DataMashup>`),
		"records.xlsx":  workbook(t, "xl/pivotCache/pivotCacheRecords1.xml", `<pivotCacheRecords><r><s v="Hoa@2024"/></r></pivotCacheRecords>`),
		"gfx.docx":      body(para(`<w:r><w:pict><v:shape o:gfxdata="` + blob + `"/></w:pict></w:r>`)),
		"binary.docx":   body(para(`<w:r><w:pict><w:binData>` + blob + `</w:binData></w:pict></w:r>`)),
	} {
		if d, bad, unscanned := Scan(name, b); bad || !unscanned {
			t.Errorf("%s: %v %q, unscanned %v; want unscanned", name, bad, d, unscanned)
		}
	}
	// Ordinary content of these places is no secret, and all of it was read.
	for name, b := range map[string][]byte{
		"plain.docx": officeFile(t, doc, wordHead+para(run("Password:"))+para(`<w:ins w:id="1" w:author="An Nguyen" w:date="2026-12-28T10:00:00Z">`+run("(see the vault)")+`</w:ins>`)+
			para(`<w:r><w:drawing><wp:positionH relativeFrom="column"><wp:posOffset>4114800</wp:posOffset></wp:positionH></w:drawing></w:r>`)+wordTail,
			"word/settings.xml", `<w:settings xmlns:w="w"><w:documentProtection w:hash="n4bQgYhMfWWaL+qgxVrQFaO/TxsrC4Is0V1sFbDwCgg=" w:salt="c2FsdHNhbHRzYWx0c2E="/><w:compat><w:compatSetting w:name="compatibilityMode" w:uri="http://schemas.microsoft.com/office/word" w:val="15"/></w:compat></w:settings>`,
			"word/styles.xml", `<w:styles xmlns:w="w"><w:style w:styleId="Heading1"><w:name w:val="heading 1"/></w:style></w:styles>`,
			"word/theme/theme1.xml", `<a:theme xmlns:a="http://schemas.openxmlformats.org/drawingml/2006/main" name="Office Theme"/>`),
		"plain.xlsx": workbook(t, "xl/styles.xml", `<styleSheet><numFmts><numFmt numFmtId="164" formatCode="_(* #,##0.00_);_(@_)"/></numFmts></styleSheet>`,
			"xl/worksheets/sheet1.xml", `<w><sheetData/><sheetProtection password="CC1A" sheet="1"/></w>`,
			"xl/workbook.xml", `<workbook xmlns:r="r"><sheets><sheet name="S" r:id="r1"/></sheets><definedNames><definedName name="Password">S!$A$1:$A$9</definedName></definedNames></workbook>`,
			"xl/pivotCache/pivotCacheDefinition1.xml", `<d><cacheFields><cacheField name="User"><sharedItems><s v="admin"/></sharedItems></cacheField></cacheFields></d>`),
	} {
		if d, bad, unscanned := Scan(name, b); bad || unscanned {
			t.Errorf("%s: %v %q, unscanned %v", name, bad, d, unscanned)
		}
	}
}
