package sr

import (
	"bytes"
	"encoding/json"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

// typefaceSource is a report whose font is a typeface.
// It is written twice, as a host and as the template that the host's
// subreport names, and each of the two has a font resolver of its own.
const typefaceSource = `report name="Registered" {
  font "body" typeface="Body" size=10
  layout width=300 height=200 {
    style font="body" color="black"
    detail height=20 {
      field text="row" left=0 top=0 width=50
SUBREPORT
    }
  }
}`

// writeTypefaces writes a report whose fonts are typefaces,
// with a subreport in a file of its own.
func writeTypefaces(test *testing.T) string {
	test.Helper()
	dir := test.TempDir()
	writeFile(test, filepath.Join(dir, "inner.kdl"),
		strings.Replace(typefaceSource, "SUBREPORT", "", 1))
	path := filepath.Join(dir, "outer.kdl")
	writeFile(test, path, strings.Replace(typefaceSource, "SUBREPORT",
		`      subreport template="inner.kdl" seq=1 data="[{}]"`, 1))
	return path
}

// The file is the program's and not the template's,
// so it is recorded as it was opened, even beside the printout.
func TestABuildRecordsARegisteredFaceAsTheHosts(test *testing.T) {
	regular, err := filepath.Abs("example/fonts/Go-Regular.ttf")
	if err != nil {
		test.Fatal(err)
	}
	test.Cleanup(ForgetTypefaces)
	err = RegisterTypeface("Body", "example/fonts/Go-Regular.ttf")
	if err != nil {
		test.Fatal(err)
	}
	tpl, err := LoadTemplate(writeTypefaces(test))
	if err != nil {
		test.Fatal(err)
	}
	var said []string
	doc, err := tpl.Build([]map[string]any{{}}, WithBuildTime(fixedTime),
		WithDiagnostics(func(text string) { said = append(said, text) }))
	if err != nil {
		test.Fatal(err)
	}
	if len(doc.Header.Warnings) != 0 || len(said) != 0 {
		test.Errorf("warnings %v, diagnostics %q", doc.Header.Warnings, said)
	}
	var out bytes.Buffer
	if err := doc.WriteNDJSON(&out, filepath.Dir(regular)); err != nil {
		test.Fatal(err)
	}
	var header struct {
		Fonts []map[string]any `json:"fonts"`
	}
	line, _, _ := strings.Cut(out.String(), "\n")
	if err := json.Unmarshal([]byte(line), &header); err != nil {
		test.Fatal(err)
	}
	if len(header.Fonts) != 1 {
		test.Fatalf("the fonts = %v", header.Fonts)
	}
	for field, want := range map[string]string{
		"requested": "Body", "resolvedBy": "host", "resolvedFace": "Go",
		"resolvedFile": filepath.ToSlash(regular),
	} {
		if header.Fonts[0][field] != want {
			test.Errorf("%s = %v, want %s", field, header.Fonts[0][field], want)
		}
	}
}

// One loaded template builds from many goroutines,
// which share the registered face and the kept one.
func TestBuildsAtOnceShareTheirFonts(test *testing.T) {
	test.Cleanup(ForgetTypefaces)
	err := RegisterTypeface("Body", "example/fonts/Go-Regular.ttf")
	if err != nil {
		test.Fatal(err)
	}
	tpl, err := LoadTemplate(writeTypefaces(test))
	if err != nil {
		test.Fatal(err)
	}
	const builds = 8
	outs := make([]string, builds)
	var wait sync.WaitGroup
	for index := range builds {
		wait.Go(func() {
			doc, err := tpl.Build([]map[string]any{{}, {}}, WithBuildTime(fixedTime))
			if err != nil {
				test.Error(err)
				return
			}
			var out bytes.Buffer
			if err := doc.WriteNDJSON(&out, ""); err != nil {
				test.Error(err)
			}
			outs[index] = out.String()
		})
	}
	wait.Wait()
	for _, out := range outs {
		if out != outs[0] {
			test.Error("two builds of one template differ")
		}
	}
}
