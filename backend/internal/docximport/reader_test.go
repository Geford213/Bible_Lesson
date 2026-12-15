package docximport

import (
	"archive/zip"
	"bytes"
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"
)

const testContentTypes = "<?xml version=\"1.0\" encoding=\"UTF-8\"?>" +
	"<Types xmlns=\"http://schemas.openxmlformats.org/package/2006/content-types\">" +
	"<Default Extension=\"rels\" ContentType=\"application/vnd.openxmlformats-package.relationships+xml\"/>" +
	"<Default Extension=\"xml\" ContentType=\"application/xml\"/>" +
	"<Override PartName=\"/word/document.xml\" ContentType=\"application/vnd.openxmlformats-officedocument.wordprocessingml.document.main+xml\"/>" +
	"</Types>"

const testRootRelationships = "<?xml version=\"1.0\" encoding=\"UTF-8\"?>" +
	"<Relationships xmlns=\"http://schemas.openxmlformats.org/package/2006/relationships\">" +
	"<Relationship Id=\"rId1\" Type=\"http://schemas.openxmlformats.org/officeDocument/2006/relationships/officeDocument\" Target=\"word/document.xml\"/>" +
	"</Relationships>"

func makeDOCX(t *testing.T, entries map[string]string) []byte {
	t.Helper()
	if _, ok := entries["[Content_Types].xml"]; !ok {
		entries["[Content_Types].xml"] = testContentTypes
	}
	if _, ok := entries["_rels/.rels"]; !ok {
		entries["_rels/.rels"] = testRootRelationships
	}
	return makeDOCXRaw(t, entries)
}

func makeDOCXRaw(t *testing.T, entries map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, value := range entries {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := io.WriteString(w, value); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

const validDocument = `<?xml version="1.0" encoding="UTF-8"?>
<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main">
<w:body><w:p><w:r><w:t>Первый абзац</w:t></w:r></w:p>
<w:p><w:r><w:t>Второй</w:t><w:tab/><w:t>абзац</w:t><w:br/><w:t>строка</w:t></w:r></w:p></w:body></w:document>`

func TestParseExtractsParagraphText(t *testing.T) {
	input := makeDOCX(t, map[string]string{"word/": "", documentPart: validDocument})
	got, err := Parse(bytes.NewReader(input))
	if err != nil {
		t.Fatalf("Parse() error = %v", err)
	}
	want := "Первый абзац\nВторой\tабзац\nстрока"
	if got.Text != want {
		t.Fatalf("Parse().Text = %q, want %q", got.Text, want)
	}
}

func TestParseRejectsMalformedAndUnsupportedArchives(t *testing.T) {
	dtd := "<!DOC" + "TYPE document [<!ENTITY x \"bad\">]><document><p><t>&x;</t></p></document>"
	cases := []struct {
		name string
		data []byte
	}{
		{"not zip", []byte("not a zip archive")},
		{"missing document", makeDOCX(t, map[string]string{"word/styles.xml": "<styles/>"})},
		{"malformed xml", makeDOCX(t, map[string]string{documentPart: "<w:document><w:p>"})},
		{"DTD", makeDOCX(t, map[string]string{documentPart: dtd})},
		{"empty text", makeDOCX(t, map[string]string{documentPart: "<document><body><p><r><t>  </t></r></p></body></document>"})},
		{"macro", makeDOCX(t, map[string]string{documentPart: validDocument, "word/vbaProject.bin": "macro"})},
		{"traversal", makeDOCX(t, map[string]string{documentPart: validDocument, "../outside.txt": "no"})},
		{"backslash path", makeDOCX(t, map[string]string{documentPart: validDocument, "word\\..\\outside.txt": "no"})},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := Parse(bytes.NewReader(tc.data)); !errors.Is(err, ErrInvalidDOCX) {
				t.Fatalf("Parse() error = %v, want ErrInvalidDOCX", err)
			}
		})
	}
}

func TestParseRejectsOversizedInput(t *testing.T) {
	input := bytes.NewReader(bytes.Repeat([]byte("x"), maxArchiveBytes+1))
	if _, err := Parse(input); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("Parse() error = %v, want ErrTooLarge", err)
	}
}

func TestParseRejectsTooManyEntries(t *testing.T) {
	entries := map[string]string{documentPart: validDocument}
	for i := 0; i < maxEntries; i++ {
		entries[fmt.Sprintf("extra/%03d.txt", i)] = ""
	}
	input := makeDOCX(t, entries)
	if _, err := Parse(bytes.NewReader(input)); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("Parse() error = %v, want ErrTooLarge", err)
	}
}

func TestParseRejectsTextLimit(t *testing.T) {
	xmlText := "<w:document xmlns:w=\"" + wordprocessingNamespace + "\"><w:body><w:p><w:r><w:t>" + strings.Repeat("x", maxExtractedBytes+1) + "</w:t></w:r></w:p></w:body></w:document>"
	input := makeDOCX(t, map[string]string{documentPart: xmlText})
	if _, err := Parse(bytes.NewReader(input)); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("Parse() error = %v, want ErrTooLarge", err)
	}
}


func TestParseRequiresValidOOXMLPackageMetadata(t *testing.T) {
	t.Run("missing content types", func(t *testing.T) {
		input := makeDOCXRaw(t, map[string]string{documentPart: validDocument, "_rels/.rels": testRootRelationships})
		if _, err := Parse(bytes.NewReader(input)); !errors.Is(err, ErrInvalidDOCX) {
			t.Fatalf("Parse() error = %v, want ErrInvalidDOCX", err)
		}
	})
	t.Run("missing root relationship", func(t *testing.T) {
		input := makeDOCXRaw(t, map[string]string{documentPart: validDocument, "[Content_Types].xml": testContentTypes})
		if _, err := Parse(bytes.NewReader(input)); !errors.Is(err, ErrInvalidDOCX) {
			t.Fatalf("Parse() error = %v, want ErrInvalidDOCX", err)
		}
	})
	t.Run("external main document relationship", func(t *testing.T) {
		rels := "<Relationships xmlns=\"http://schemas.openxmlformats.org/package/2006/relationships\"><Relationship Id=\"rId1\" Type=\"http://schemas.openxmlformats.org/officeDocument/2006/relationships/officeDocument\" Target=\"https://attacker.invalid/document.xml\"/></Relationships>"
		input := makeDOCX(t, map[string]string{documentPart: validDocument, "_rels/.rels": rels})
		if _, err := Parse(bytes.NewReader(input)); !errors.Is(err, ErrInvalidDOCX) {
			t.Fatalf("Parse() error = %v, want ErrInvalidDOCX", err)
		}
	})
	t.Run("external relationship in nested part", func(t *testing.T) {
		rels := "<Relationships xmlns=\"http://schemas.openxmlformats.org/package/2006/relationships\"><Relationship Id=\"rId1\" Type=\"http://schemas.openxmlformats.org/officeDocument/2006/relationships/attachedTemplate\" Target=\"https://attacker.invalid/template.dotx\" TargetMode=\"External\"/></Relationships>"
		input := makeDOCX(t, map[string]string{documentPart: validDocument, "word/_rels/document.xml.rels": rels})
		if _, err := Parse(bytes.NewReader(input)); !errors.Is(err, ErrInvalidDOCX) {
			t.Fatalf("Parse() error = %v, want ErrInvalidDOCX", err)
		}
	})
	t.Run("external hyperlinks are ignored and not fetched", func(t *testing.T) {
		rels := "<Relationships xmlns=\"http://schemas.openxmlformats.org/package/2006/relationships\"><Relationship Id=\"rId1\" Type=\"http://schemas.openxmlformats.org/officeDocument/2006/relationships/hyperlink\" Target=\"https://example.invalid/\" TargetMode=\"External\"/></Relationships>"
		input := makeDOCX(t, map[string]string{documentPart: validDocument, "word/_rels/document.xml.rels": rels})
		if _, err := Parse(bytes.NewReader(input)); err != nil {
			t.Fatalf("Parse() should ignore inert external hyperlinks, got %v", err)
		}
	})
}

func TestParseRejectsDuplicateZIPNames(t *testing.T) {
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, entry := range []struct{ name, value string }{
		{"[Content_Types].xml", testContentTypes},
		{"_rels/.rels", testRootRelationships},
		{documentPart, validDocument},
		{"WORD/DOCUMENT.XML", validDocument},
	} {
		w, err := zw.Create(entry.name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := io.WriteString(w, entry.value); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := Parse(bytes.NewReader(buf.Bytes())); !errors.Is(err, ErrInvalidDOCX) {
		t.Fatalf("Parse() error = %v, want ErrInvalidDOCX", err)
	}
}

func TestParseExtractsOnlyWordprocessingMLBody(t *testing.T) {
	withOtherParts := strings.Replace(validDocument,
		"</w:body></w:document>",
		"</w:body><w:footnote><w:p><w:r><w:t>Не включать</w:t></w:r></w:p></w:footnote></w:document>", 1)
	got, err := Parse(bytes.NewReader(makeDOCX(t, map[string]string{documentPart: withOtherParts})))
	if err != nil {
		t.Fatalf("Parse() error = %v", err)
	}
	if strings.Contains(got.Text, "Не включать") {
		t.Fatalf("text outside the main document body was extracted: %q", got.Text)
	}
}

func TestParseRejectsWrongWordprocessingMLNamespace(t *testing.T) {
	wrong := strings.ReplaceAll(validDocument, wordprocessingNamespace, "urn:attacker:fake-word")
	if _, err := Parse(bytes.NewReader(makeDOCX(t, map[string]string{documentPart: wrong}))); !errors.Is(err, ErrInvalidDOCX) {
		t.Fatalf("Parse() error = %v, want ErrInvalidDOCX", err)
	}
}

func TestParseRejectsMacroEnabledContentType(t *testing.T) {
	contentTypes := strings.Replace(testContentTypes, documentContentType,
		"application/vnd.ms-word.document.macroEnabled.main+xml", 1)
	input := makeDOCX(t, map[string]string{documentPart: validDocument, "[Content_Types].xml": contentTypes})
	if _, err := Parse(bytes.NewReader(input)); !errors.Is(err, ErrInvalidDOCX) {
		t.Fatalf("Parse() error = %v, want ErrInvalidDOCX", err)
	}
}

func TestParseRejectsExcessiveXMLDepth(t *testing.T) {
	deep := strings.Replace(validDocument, "<w:body>",
		"<w:body><w:p>"+strings.Repeat("<w:r>", maxXMLDepth)+"<w:t>текст</w:t>"+
			strings.Repeat("</w:r>", maxXMLDepth)+"</w:p>", 1)
	if _, err := Parse(bytes.NewReader(makeDOCX(t, map[string]string{documentPart: deep}))); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("Parse() error = %v, want ErrTooLarge", err)
	}
}

func TestParseRejectsExcessiveXMLTokens(t *testing.T) {
	runs := strings.Repeat("<w:r/>", maxXMLTokens/2+1)
	document := strings.Replace(validDocument, "<w:body>", "<w:body><w:p>"+runs+"<w:r><w:t>Текст</w:t></w:r></w:p>", 1)
	if _, err := Parse(bytes.NewReader(makeDOCX(t, map[string]string{documentPart: document}))); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("Parse() error = %v, want ErrTooLarge", err)
	}
}
