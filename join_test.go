package sr

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/a1s/sr/printout"
)

// partSource is a report with a font, an image, an outline entry,
// and a character that its font does not have.
const partSource = `report name="NAME" {
  font "body" file="FACE" size=SIZE
  records { member "a" type="int" }
  layout width=200 height=100 leftmargin=5 rightmargin=5 topmargin=5 bottommargin=5 {
    style font="body" color="black"
    title height=20 {
      outline title="'NAME'" name="'top'"
      image file="logo.png" left=0 top=0 width=10 height=10
      field text="中" left=20 top=0 width=20 height=10
    }
    group "a" expr="a" {
      detail height=10 {
        field expr="'%d' % a" left=0 top=0 width=50 height=10
      }
    }
    summary height=10 {
      xref type="outline" target="'top'" left=0 top=0 width=20 height=10 {
        field text="up" left=0 top=0 width=20 height=10
      }
    }
  }
}`

// builtPart builds a printout whose font and image are its own.
func builtPart(
	test *testing.T,
	name string,
	size int,
	shade color.RGBA,
) *Printout {
	test.Helper()
	dir := test.TempDir()
	picture := image.NewRGBA(image.Rect(0, 0, 4, 4))
	for index := range 16 {
		picture.SetRGBA(index%4, index/4, shade)
	}
	var raw bytes.Buffer
	if err := png.Encode(&raw, picture); err != nil {
		test.Fatal(err)
	}
	if err := os.WriteFile(
		filepath.Join(dir, "logo.png"), raw.Bytes(), 0o600); err != nil {
		test.Fatal(err)
	}
	face, err := filepath.Abs("example/fonts/Go-Regular.ttf")
	if err != nil {
		test.Fatal(err)
	}
	source := strings.NewReplacer("NAME", name, "FACE", filepath.ToSlash(face),
		"SIZE", fmt.Sprint(size)).Replace(partSource)
	return buildStringAt(test, filepath.Join(dir, "report.kdl"), source,
		[]map[string]any{{"a": 1}, {"a": 2}})
}

// Two printouts that a build made join into one that the renderer takes,
// and so do the two read back from files in different directories.
func TestBuiltPrintoutsJoinIntoOneTheRendererTakes(test *testing.T) {
	one := builtPart(test, "One", 8, color.RGBA{R: 200, A: 255})
	two := builtPart(test, "Two", 9, color.RGBA{B: 200, A: 255})

	reread := func(doc *Printout, name string) *Printout {
		path := filepath.Join(test.TempDir(), name)
		if err := doc.WriteFile(path); err != nil {
			test.Fatal(err)
		}
		back, err := printout.ReadFile(path)
		if err != nil {
			test.Fatal(err)
		}
		return back
	}
	cases := []struct {
		name  string
		parts []*Printout
	}{
		{"built", []*Printout{one, two}},
		{"read back", []*Printout{
			reread(one, "one.srp.jsonl"), reread(two, "two.srp.cbor")}},
	}
	for _, tt := range cases {
		test.Run(tt.name, func(test *testing.T) {
			doc, err := printout.Join(tt.parts...)
			if err != nil {
				test.Fatal(err)
			}
			if err := doc.Validate(); err != nil {
				test.Fatal(err)
			}
			if fonts := doc.Header.Fonts; len(fonts) != 2 ||
				fonts[0].Name != "body" || fonts[1].Name != "body-2" {
				test.Errorf("the fonts = %+v", fonts)
			}
			if doc.Header.Data["logo.png"] == nil ||
				doc.Header.Data["logo.png-2"] == nil {
				test.Error("the two images do not have two entries")
			}
			if doc.Header.GroupRuns["a"] != 4 || doc.Header.GroupKeys["a"] != 4 {
				test.Errorf("the groups = %v and %v",
					doc.Header.GroupRuns, doc.Header.GroupKeys)
			}
			var said []string
			for _, warning := range doc.Header.Warnings {
				said = append(said, warning.Message)
			}
			want := []string{printout.MissingGlyph("body", '中'),
				printout.MissingGlyph("body-2", '中')}
			if strings.Join(said, "\n") != strings.Join(want, "\n") {
				test.Errorf("the warnings = %q", said)
			}
			pages, _ := renderScan(test, doc)
			checkRendered(test, doc, pages)
		})
	}
}
