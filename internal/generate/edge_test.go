package generate

import (
	"errors"
	"path/filepath"
	"strings"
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

type fakeFile struct {
	writeErr error
	syncErr  error
	closeErr error
	closed   bool
}

func (f *fakeFile) WriteString(string) (int, error) {
	if f.writeErr != nil {
		return 0, f.writeErr
	}
	return 1, nil
}

func (f *fakeFile) Sync() error {
	return f.syncErr
}

func (f *fakeFile) Close() error {
	f.closed = true
	return f.closeErr
}

func TestWriteOneReportsFileErrors(t *testing.T) {
	orig := openExclusive
	t.Cleanup(func() { openExclusive = orig })
	writeErr := errors.New("write failed")
	syncErr := errors.New("sync failed")
	closeErr := errors.New("close failed")
	tests := []struct {
		name string
		file *fakeFile
		want []error
	}{
		{name: "write", file: &fakeFile{writeErr: writeErr}, want: []error{writeErr}},
		{name: "write and close", file: &fakeFile{writeErr: writeErr, closeErr: closeErr}, want: []error{writeErr, closeErr}},
		{name: "sync", file: &fakeFile{syncErr: syncErr}, want: []error{syncErr}},
		{name: "sync and close", file: &fakeFile{syncErr: syncErr, closeErr: closeErr}, want: []error{syncErr, closeErr}},
		{name: "close", file: &fakeFile{closeErr: closeErr}, want: []error{closeErr}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			openExclusive = func(string) (exclusiveFile, error) {
				return test.file, nil
			}
			err := writeOne(filepath.Join(t.TempDir(), "unit", "terragrunt.hcl"), "keep\n")
			if err == nil {
				t.Fatal("writeOne succeeded")
			}
			for _, want := range test.want {
				if !errors.Is(err, want) {
					t.Fatalf("error = %v, want %v", err, want)
				}
			}
			if !test.file.closed {
				t.Fatal("file was not closed")
			}
		})
	}
}

func TestListenerActionBlocks(t *testing.T) {
	for _, tc := range []struct{ actions, want string }{
		{`[{"Type":"forward","Order":1,"Groups":[{"ARN":"tg","Weight":1}]}]`, "weight = 1"},
		{`[{"Type":"redirect","Redirect":{"protocol":"HTTPS"}}]`, "redirect {"},
		{`[{"Type":"fixed-response","Fixed":{"status_code":"404"}}]`, "fixed_response {"},
		{"!", ""}, {`[{"Type":"redirect","Redirect":{"bad key":"v"}}]`, ""}, {`[{"Type":"unknown"}]`, ""},
	} {
		r := inventory.Resource{Type: "aws_lb_listener", ID: "listener", Managed: inventory.StatusUnmanaged, Attributes: map[string]string{"default_actions": tc.actions}}
		blocks, err := listenerBlocks(r)
		if tc.want == "" {
			if err == nil {
				t.Fatal(tc)
			}
			if _, err := Write(t.TempDir(), inventory.Inventory{Resources: []inventory.Resource{r}}, catalog.Public()); err == nil {
				t.Fatal("invalid listener accepted")
			}
			continue
		}
		if err != nil || len(blocks) != 1 || !strings.Contains(blocks[0], tc.want) {
			t.Fatalf("%v %v", blocks, err)
		}
	}
	for _, raw := range []string{"!", `{"tg":{"container_port":0}}`} {
		_, _, _, err := convertInput(inventory.Resource{Attributes: map[string]string{"load_balancer_bindings": raw}}, catalog.Input{Convert: catalog.ConvertBindings})
		if err == nil {
			t.Fatal(raw)
		}
	}
}
