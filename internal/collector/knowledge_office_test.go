package collector

import (
	"archive/zip"
	"bytes"
	"io"
	"path/filepath"
	"testing"

	kb "missioncontrol/internal/knowledge"
)

// An export leaves out a Word file with a secret in deleted text, and marks one that has
// something that cannot be searched.
func TestKnowledgeCollectOffice(t *testing.T) {
	t.Parallel()
	word := func(body string, more ...string) string {
		var b bytes.Buffer
		z := zip.NewWriter(&b)
		parts := append([]string{"word/document.xml", `<w:document xmlns:w="w"><w:body><w:p><w:r><w:t>hello</w:t></w:r>` + body + `</w:p></w:body></w:document>`}, more...)
		for i := 0; i < len(parts); i += 2 {
			f, err := z.Create(parts[i])
			if err != nil {
				t.Fatal(err)
			}
			_, _ = io.WriteString(f, parts[i+1])
		}
		if err := z.Close(); err != nil {
			t.Fatal(err)
		}
		return b.String()
	}
	w := newKnowledgeWorld(t)
	w.write(map[string]string{
		"work/of/deleted.docx": word(`<w:del w:id="1" w:author="An"><w:r><w:delText>Mật khẩu: Hoa@2024</w:delText></w:r></w:del>`),
		"work/of/note.docx":    word(`<!-- Password: Hoa@2024 -->`),
		"work/of/picture.docx": word("", "word/media/image1.png", "\x89PNG"),
		"work/of/plain.docx":   word(`<w:del w:id="1" w:author="An"><w:r><w:delText>old words</w:delText></w:r></w:del>`),
	})
	w.run()
	a, why, id := w.ask(kb.Request{Op: kb.OpCollect, Sources: []kb.CollectSource{{Key: "of", Scope: "workspace", Source: kb.Source{Path: filepath.Join(w.root, "of"), About: "x"}}}}, nil)
	if why != "" {
		t.Fatal(why)
	}
	p, err := kb.ReadZip(w.srv.Bundle(id))
	if err != nil {
		t.Fatal(err)
	}
	unscanned := map[string]bool{}
	for _, f := range p.Files {
		unscanned[f.Path] = f.Unscanned
	}
	if len(unscanned) != 2 || !unscanned["files/of/picture.docx"] || unscanned["files/of/plain.docx"] {
		t.Errorf("files and whether they are marked: %v", unscanned)
	}
	reasons := map[string]string{}
	for _, x := range a.Collect.Excluded {
		reasons[x.Path] = x.Reason
	}
	if len(reasons) != 2 || reasons["of/deleted.docx"] != kb.ReasonSecretContent || reasons["of/note.docx"] != kb.ReasonSecretContent {
		t.Errorf("left out: %v", reasons)
	}
}
