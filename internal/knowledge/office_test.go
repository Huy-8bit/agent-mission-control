package knowledge

import (
	"strings"
	"testing"
)

const (
	wordHead = `<w:document xmlns:w="w" xmlns:wp="wp" xmlns:r="r" xmlns:mc="mc" xmlns:v="v"><w:body>`
	wordTail = `</w:body></w:document>`
)

func run(s string) string {
	return `<w:r><w:rPr><w:b/><w:sz w:val="24"/></w:rPr><w:t xml:space="preserve">` + s + `</w:t></w:r>`
}
func deleted(s string) string {
	return `<w:del w:id="1" w:author="An"><w:r><w:rPr><w:b/></w:rPr><w:delText xml:space="preserve">` + s + `</w:delText></w:r></w:del>`
}
func para(s ...string) string {
	return `<w:p><w:pPr><w:jc w:val="left"/></w:pPr>` + strings.Join(s, "") + `</w:p>`
}

func workbook(t testing.TB, more ...string) []byte {
	parts := map[string]string{"xl/workbook.xml": `<workbook xmlns:r="r"><sheets><sheet name="S" r:id="r1"/></sheets></workbook>`, "xl/_rels/workbook.xml.rels": `<R><Relationship Id="r1" Target="worksheets/sheet1.xml"/></R>`,
		"xl/worksheets/sheet1.xml": `<w><sheetData><row><c t="inlineStr"><is><t>hello</t></is></c></row></sheetData></w>`}
	for i := 0; i < len(more); i += 2 {
		parts[more[i]] = more[i+1]
	}
	var l []string
	for n, s := range parts {
		l = append(l, n, s)
	}
	return officeFile(t, l...)
}

// What a reader does not see is in the file all the same, and goes out with it.
func TestOfficeHidesNoSecret(t *testing.T) {
	t.Parallel()
	const doc, secret = "word/document.xml", "Abc@12345"
	body := func(s ...string) []byte { return officeFile(t, doc, wordHead+strings.Join(s, "")+wordTail) }
	part := func(name string, s ...string) []byte {
		return officeFile(t, doc, wordText("hello"), name, `<w:x xmlns:w="w">`+strings.Join(s, "")+`</w:x>`)
	}
	split := run("Mật ") + `<w:proofErr w:type="spellStart"/>` + run("khẩu: Ab") + `<w:bookmarkStart w:id="0"/>` + run("c@12345")
	cell := func(s string) string { return `<w:tc><w:p>` + s + `</w:p></w:tc>` }
	slide := func(more ...string) []byte {
		return officeFile(t, append([]string{"ppt/presentation.xml", "<p/>", "ppt/slides/slide1.xml", wordText("hello")}, more...)...)
	}
	for name, b := range map[string][]byte{
		"deleted.docx":        body(para(run("hello")), para(deleted("Password: "+secret))),
		"value.docx":          body(para(run("Password: "), deleted(secret), `<w:ins w:id="2">`+run("(see the vault)")+`</w:ins>`)),
		"label.docx":          body(para(deleted("Mật khẩu: "), run(secret))),
		"runs.docx":           body(para(deleted("Pass"), deleted("word: Ab"), deleted("c@12345"))),
		"insdel.docx":         body(para(run("Password: "), `<w:ins w:id="2">`+run("x")+deleted(secret)+`</w:ins>`, run("(vault)"))),
		"split.docx":          body(para(split)),
		"moved.docx":          body(para(run("Password: "), `<w:moveFrom w:id="3">`+run(secret)+`</w:moveFrom>`, `<w:ins w:id="2">`+run("(vault)")+`</w:ins>`)),
		"cell.docx":           body(`<w:tbl><w:tr>` + cell(run("User")) + cell(run("Mật khẩu")) + `</w:tr><w:tr>` + cell(run("admin")) + cell(deleted(secret)) + `</w:tr></w:tbl>`),
		"next.docx":           body(para(run("Password:")), para(deleted(secret)), para(run("(vault)"))),
		"field.docx":          body(para(`<w:r><w:instrText> HYPERLINK "https://</w:instrText></w:r><w:r><w:instrText>admin:`+secret+`@host/x" </w:instrText></w:r>`, run("link"))),
		"delfield.docx":       body(para(`<w:del w:id="4"><w:r><w:delInstrText> COMMENTS "Password: ` + secret + `" </w:delInstrText></w:r></w:del>`)),
		"simple.docx":         body(para(`<w:fldSimple w:instr=" QUOTE &quot;Password: `+secret+`&quot; ">`, run("x"), `</w:fldSimple>`)),
		"alt.docx":            body(para(`<w:r><w:drawing><wp:docPr id="1" name="P" descr="Password: ` + secret + `"/></w:drawing></w:r>`)),
		"variable.docx":       part("word/settings.xml", `<w:docVars><w:docVar w:name="Password" w:val="`+secret+`"/></w:docVars>`),
		"comment.docx":        part("word/comments.xml", `<w:comment w:id="1">`, para(split), `</w:comment>`),
		"delcomment.docx":     part("word/comments.xml", `<w:comment w:id="1">`, para(run("Password: "), deleted(secret), run("(vault)")), `</w:comment>`),
		"footnote.docx":       part("word/footnotes.xml", `<w:footnote w:id="1">`, para(deleted("Password: Ab"), deleted("c@12345")), `</w:footnote>`),
		"endnote.docx":        part("word/endnotes.xml", `<w:endnote w:id="1">`, para(split), `</w:endnote>`),
		"header.docx":         part("word/header3.xml", para(split)),
		"footer.docx":         part("word/footer1.xml", para(run("Password: "), deleted(secret), run("(vault)"))),
		"glossary.docx":       part("word/glossary/document.xml", para(split)),
		"property.docx":       officeFile(t, doc, wordText("hello"), "docProps/custom.xml", `<P xmlns:vt="v"><property name="Password"><vt:lpwstr>`+secret+`</vt:lpwstr></property></P>`),
		"other-main.docx":     officeFile(t, doc, wordText("hello"), "word/document2.xml", `<w:x xmlns:w="w">`+para(split)+`</w:x>`),
		"comment.xlsx":        workbook(t, "xl/comments1.xml", `<comments><commentList><comment ref="A1"><text><r><rPr><b/></rPr><t>Password: Ab</t></r><r><rPr><sz val="9"/></rPr><t>c@12345</t></r></text></comment></commentList></comments>`),
		"thread.xlsx":         workbook(t, "xl/threadedComments/threadedComment1.xml", `<T><threadedComment ref="A1"><text>Password: `+secret+`</text></threadedComment></T>`),
		"vml.xlsx":            workbook(t, "xl/drawings/vmlDrawing1.vml", `<xml xmlns:v="v"><v:shape><v:textbox><div>Password: `+secret+`</div></v:textbox></v:shape></xml>`),
		"hidden.xlsx":         workbook(t, "xl/workbook.xml", `<workbook xmlns:r="r"><sheets><sheet name="S" state="veryHidden" r:id="r1"/></sheets></workbook>`, "xl/worksheets/sheet1.xml", `<w><sheetData><row hidden="1"><c t="inlineStr"><is><t>Password: `+secret+`</t></is></c></row></sheetData></w>`),
		"unlisted.xlsx":       workbook(t, "xl/worksheets/sheet9.xml", `<w><sheetData><row><c t="inlineStr"><is><t>User</t></is></c><c t="inlineStr"><is><t>Password</t></is></c></row><row><c t="inlineStr"><is><t>a</t></is></c><c t="inlineStr"><is><t>`+secret+`</t></is></c></row></sheetData></w>`),
		"unused.xlsx":         workbook(t, "xl/sharedStrings.xml", `<sst><si><r><t>Password: Ab</t></r><r><rPr><b/></rPr><t>c@12345</t></r></si></sst>`),
		"formula.xlsx":        workbook(t, "xl/worksheets/sheet1.xml", `<w><sheetData><row><c><f>HYPERLINK("https://admin:`+secret+`@host")</f><v>1</v></c></row></sheetData></w>`),
		"name.xlsx":           workbook(t, "xl/workbook.xml", `<workbook xmlns:r="r"><sheets><sheet name="S" r:id="r1"/></sheets><definedNames><definedName name="Password">"`+secret+`"</definedName></definedNames></workbook>`),
		"prompt.xlsx":         workbook(t, "xl/worksheets/sheet1.xml", `<w><sheetData/><dataValidations><dataValidation promptTitle="Password" prompt="`+secret+`"/></dataValidations></w>`),
		"printed.xlsx":        workbook(t, "xl/worksheets/sheet1.xml", `<w><sheetData/><headerFooter><oddHeader>Password: `+secret+`</oddHeader></headerFooter></w>`),
		"notes.pptx":          slide("ppt/notesSlides/notesSlide1.xml", `<n><p><r><rPr><b/></rPr><t>Password: Ab</t></r><r><t>c@12345</t></r></p></n>`),
		"comment.pptx":        slide("ppt/comments/comment1.xml", `<p:cmLst xmlns:p="p"><p:cm><p:text>Password: `+secret+`</p:text></p:cm></p:cmLst>`),
		"modern-comment.pptx": slide("ppt/comments/modernComment_1.xml", `<c><txBody><p><r><t>Password: Ab</t></r><r><t>c@12345</t></r></p></txBody></c>`),
		"alt.pptx":            slide("ppt/slides/slide3.xml", `<s><pic><cNvPr id="1" descr="Password: `+secret+`"/></pic></s>`),
		"master.pptx":         slide("ppt/slideMasters/slideMaster1.xml", `<s><p><r><t>Password: Ab</t></r><r><t>c@12345</t></r></p></s>`),
		"hidden.pptx":         slide("ppt/slides/slide2.xml", `<s show="0"><p><r><t>Password: `+secret+`</t></r></p></s>`),
	} {
		d, bad, _ := Scan(name, b)
		if !bad {
			t.Errorf("%s was judged clean", name)
		}
		if strings.Contains(d, "Abc") || strings.Contains(d, "12345") {
			t.Errorf("%s: the detail shows the secret: %s", name, d)
		}
	}
	// Ordinary changes and descriptions are no secrets, and all of the file was read.
	for name, b := range map[string][]byte{
		"a.docx": body(para(run("Password policy: at least "), deleted("8"), `<w:ins w:id="2">`+run("12")+`</w:ins>`, run(" characters")), para(`<w:r><w:instrText> PAGEREF _Toc123456789 \h </w:instrText></w:r>`), para(`<w:r><w:drawing><wp:docPr id="1" name="Picture 1" descr="Login screen"/></w:drawing></w:r>`)),
		"b.docx": part("word/styles.xml", `<w:style w:styleId="Heading1"/>`),
		"c.xlsx": workbook(t, "xl/sharedStrings.xml", `<sst><si><t>Password</t></si><si><t>Screen12</t></si><si><t>Step2024</t></si></sst>`, "xl/worksheets/sheet1.xml", `<w><sheetData><row><c><f>SUM(A1:A9)</f><v>1</v></c><c t="s"><v>1</v></c></row></sheetData></w>`),
		"d.pptx": slide("ppt/slideMasters/slideMaster1.xml", `<s><p><r><t>Click to edit</t></r></p></s>`),
	} {
		if d, bad, unscanned := Scan(name, b); bad || unscanned {
			t.Errorf("%s: %v %q, unscanned %v", name, bad, d, unscanned)
		}
	}
}
