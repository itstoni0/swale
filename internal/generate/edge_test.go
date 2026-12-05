package generate

import (
	"errors"
	"testing"

	"github.com/itstoni0/swale/internal/catalog"
	"github.com/itstoni0/swale/internal/inventory"
)

func TestRendererDefensiveBranches(t *testing.T) {
	first, rest, align := renderValue(nil, 2)
	if first != `""` || rest != nil || !align {
		t.Fatalf("nil value = %q %#v %v", first, rest, align)
	}
	text, ok := oneLineObject([]attrValue{{
		name:  "bad",
		value: heredocValue{body: "x"},
	}})
	if ok || text != "" {
		t.Fatalf("object = %q %v", text, ok)
	}
	_, _, err := scalarText(inventory.Resource{Type: "aws_vpc", ID: "vpc-1"}, catalog.Input{
		To:      "name",
		Convert: "nope",
	}, "x")
	if !errors.Is(err, ErrConvert) {
		t.Fatalf("error = %v", err)
	}
	_, _, _, err = convertScalar(inventory.Resource{
		Type: "aws_security_group",
		ID:   "sg-1",
		Links: []inventory.Link{{
			Relation:   "member_of",
			TargetType: "aws_vpc",
			TargetID:   "vpc-1",
		}},
	}, catalog.Input{
		From:    "link:member_of:aws_vpc",
		To:      "vpc_id",
		Type:    catalog.TypeBool,
		Convert: catalog.ConvertBool,
	})
	if !errors.Is(err, ErrConvert) {
		t.Fatalf("link error = %v", err)
	}
}
