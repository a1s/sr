package sr

import (
	"strings"
	"testing"
)

// buyer and purchase refer to each other,
// as the two ends of a relationship that a database library loads do.
type buyer struct {
	Name      string
	Purchases []*purchase
}

type purchase struct {
	Number int
	Buyer  *buyer
}

// The template does not declare the member that leads back.
// The build reads every field all the same, and has to stop.
func TestARecordThatLeadsBackToItselfIsRefused(test *testing.T) {
	source := `report name="Purchases" {
  font "body" file="example/fonts/Go-Regular.ttf" size=10
  records { member "Number" type="int" }
  layout width=200 height=60 {
    style font="body"
    detail height=10 { field expr="Number" left=0 top=0 width=50 height=10 }
  }
}`
	tpl, err := ParseTemplate("purchases.kdl", source)
	if err != nil {
		test.Fatal(err)
	}
	one := &purchase{Number: 1, Buyer: &buyer{Name: "MARY"}}
	if _, err := tpl.Build([]*purchase{one}); err != nil {
		test.Fatal(err)
	}
	one.Buyer.Purchases = []*purchase{one}
	_, err = tpl.Build([]*purchase{one})
	want := `record 0: member "Buyer": nested more than 100 deep`
	if err == nil || !strings.HasSuffix(err.Error(), want) {
		test.Errorf("got %v\nwant %s", err, want)
	}
}

// A template can make such a value with no help from the program.
func TestATemplateCannotEndTheProgramWithItsData(test *testing.T) {
	source := `report name="Loop" {
  font "body" file="example/fonts/Go-Regular.ttf" size=10
  layout width=200 height=60 {
    style font="body"
    embedded "inner" {
      detail height=5 { field expr="1" left=0 top=0 width=50 height=5 }
    }
    detail height=10 {
      subreport embedded="inner" seq=1 inline=#true data="DATA"
    }
  }
}`
	loop := "(lambda box: [box.update([('self', box)]), [box]][1])({})"
	tpl, err := ParseTemplate("loop.kdl",
		strings.Replace(source, "DATA", loop, 1))
	if err != nil {
		test.Fatal(err)
	}
	_, err = tpl.Build([]map[string]any{{}})
	want := "element 0: nested more than 100 deep"
	if err == nil || !strings.HasSuffix(err.Error(), want) {
		test.Errorf("got %v\nwant %s", err, want)
	}
}
