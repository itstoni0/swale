package generate

import (
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/itstoni0/swale/internal/catalog"
	"github.com/itstoni0/swale/internal/discover/alb"
	"github.com/itstoni0/swale/internal/inventory"
)

type lineValue struct {
	text string
}

type listValue struct {
	items []lineValue
}

type objectValue struct {
	attrs []attrValue
}

type attrValue struct {
	comments []string
	name     string
	value    any
}

var hclIdent = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// These are the version constraints of a generated root.
// Each value is the highest minimum of the modules in the public catalog.
// The provider constraint does not permit the next major version, which can change a default value.
const (
	terraformVersion   = ">= 1.11.1"
	awsProviderVersion = "~> 6.71"
)

// block is one HCL block.
type block struct {
	kind   string
	labels []string
	attrs  []attrValue
	blocks []block
}

// render returns the block in the format of terraform fmt, without a new line at the end.
func (b block) render(indent int) string {
	pad := strings.Repeat(" ", indent)
	var out strings.Builder
	out.WriteString(pad + b.kind)
	for _, label := range b.labels {
		out.WriteString(" " + quoteHCL(label))
	}
	out.WriteString(" {\n")
	out.WriteString(formatAttrs(b.attrs, indent+2))
	for i, child := range b.blocks {
		if i > 0 || len(b.attrs) > 0 {
			out.WriteByte('\n')
		}
		out.WriteString(child.render(indent+2) + "\n")
	}
	out.WriteString(pad + "}")
	return out.String()
}

// unitFile renders the code of one resource.
// name is the name of the module block or of the resource block.
// unitFile also returns the inventory attributes that the code uses.
func unitFile(res inventory.Resource, entry catalog.Entry, name string) (string, map[string]struct{}, error) {
	inputs, consumed, err := buildInputs(res, entry)
	if err != nil {
		return "", nil, err
	}
	id, err := importID(res)
	if err != nil {
		return "", nil, err
	}
	if entry.Source == "" {
		var nested []block
		if res.Type == alb.TypeListener {
			if nested, err = listenerBlocks(res); err != nil {
				return "", nil, err
			}
		}
		// The catalog address gives the resource type and an optional index.
		// The name in the address is not used, because each resource in a root needs a different name.
		typ, _, _ := strings.Cut(entry.Address, ".")
		address := typ + "." + name
		if strings.HasSuffix(entry.Address, "[0]") {
			address += "[0]"
			inputs = append([]attrValue{{name: "count", value: lineValue{text: "1"}}}, inputs...)
		}
		return renderFile([]string{
			"This file imports an existing resource.",
			"The catalog has no module that fits this type.",
		}, []block{
			{kind: "resource", labels: []string{typ, name}, attrs: inputs, blocks: nested},
			importBlock(address, id),
		}), consumed, nil
	}
	children := childImports(res, entry)
	source := attrValue{name: "source", value: lineValue{text: quoteHCL(moduleSource(entry))}}
	module := block{kind: "module", labels: []string{name}, attrs: append([]attrValue{source}, inputs...)}
	blocks := []block{module}
	for _, address := range append([]string{entry.Address}, children...) {
		blocks = append(blocks, importBlock("module."+name+"."+address, id))
	}
	comments := []string{"This file imports an existing resource."}
	if len(children) > 0 {
		comments = append(comments, "The file also imports the resources that the module creates for it.")
	}
	return renderFile(comments, blocks), consumed, nil
}

// providersFile renders the terraform block and the provider block of one root.
func providersFile(account, region string) string {
	return renderFile([]string{
		"Swale writes no backend, because it does not know where the state must be.",
		"Add a backend to the terraform block before the first apply.",
		"The provider refuses the credentials of each account that is not in allowed_account_ids.",
	}, []block{
		{
			kind:  "terraform",
			attrs: []attrValue{{name: "required_version", value: lineValue{text: quoteHCL(terraformVersion)}}},
			blocks: []block{{kind: "required_providers", attrs: []attrValue{
				{name: "aws", value: objectValue{attrs: []attrValue{
					{name: "source", value: lineValue{text: quoteHCL("hashicorp/aws")}},
					{name: "version", value: lineValue{text: quoteHCL(awsProviderVersion)}},
				}}},
			}}},
		},
		{kind: "provider", labels: []string{"aws"}, attrs: []attrValue{
			{name: "region", value: lineValue{text: quoteHCL(region)}},
			{name: "allowed_account_ids", value: listValue{items: []lineValue{{text: quoteHCL(account)}}}},
		}},
	})
}

func moduleSource(entry catalog.Entry) string {
	if strings.HasPrefix(entry.Source, "git::") {
		return entry.Source + "?ref=" + entry.Version
	}
	return "git::" + entry.Source + "?ref=" + entry.Version
}

func importBlock(address, id string) block {
	return block{kind: "import", attrs: []attrValue{
		{name: "to", value: lineValue{text: address}},
		{name: "id", value: lineValue{text: quoteHCL(id)}},
	}}
}

func renderFile(comments []string, blocks []block) string {
	var b strings.Builder
	for _, comment := range comments {
		b.WriteString("# " + comment + "\n")
	}
	for _, item := range blocks {
		b.WriteString("\n" + item.render(0) + "\n")
	}
	return b.String()
}

type renderedAttr struct {
	comments []string
	name     string
	first    string
	rest     []string
	align    bool
}

func formatAttrs(attrs []attrValue, indent int) string {
	items := make([]renderedAttr, len(attrs))
	for i, attr := range attrs {
		first, rest, align := renderValue(attr.value, indent)
		items[i] = renderedAttr{
			comments: attr.comments,
			name:     keyName(attr.name),
			first:    first,
			rest:     rest,
			align:    align,
		}
	}
	var b strings.Builder
	pad := strings.Repeat(" ", indent)
	for i := 0; i < len(items); {
		if !items[i].align {
			writeAttr(&b, pad, items[i], 0)
			i++
			continue
		}
		j := i + 1
		for j < len(items) && items[j].align && len(items[j].comments) == 0 {
			j++
		}
		width := 0
		for _, item := range items[i:j] {
			width = max(width, utf8.RuneCountInString(item.name))
		}
		for _, item := range items[i:j] {
			writeAttr(&b, pad, item, width)
		}
		i = j
	}
	return b.String()
}

func writeAttr(b *strings.Builder, pad string, item renderedAttr, width int) {
	for _, comment := range item.comments {
		b.WriteString(pad)
		b.WriteString("# ")
		b.WriteString(comment)
		b.WriteByte('\n')
	}
	spaces := max(0, width-utf8.RuneCountInString(item.name))
	b.WriteString(pad)
	b.WriteString(item.name)
	b.WriteString(strings.Repeat(" ", spaces))
	b.WriteString(" = ")
	b.WriteString(item.first)
	b.WriteByte('\n')
	for _, line := range item.rest {
		b.WriteString(line)
		b.WriteByte('\n')
	}
}

func renderValue(v any, indent int) (string, []string, bool) {
	switch typed := v.(type) {
	case lineValue:
		return typed.text, nil, true
	case listValue:
		return renderList(typed.items)
	case objectValue:
		return renderObject(typed.attrs, indent)
	default:
		return `""`, nil, true
	}
}

func renderList(items []lineValue) (string, []string, bool) {
	parts := make([]string, len(items))
	for i, item := range items {
		parts[i] = item.text
	}
	return "[" + strings.Join(parts, ", ") + "]", nil, true
}

func renderObject(attrs []attrValue, indent int) (string, []string, bool) {
	if text, ok := oneLineObject(attrs); ok {
		return text, nil, true
	}
	inner := formatAttrs(attrs, indent+2)
	lines := strings.Split(strings.TrimSuffix(inner, "\n"), "\n")
	lines = append(lines, strings.Repeat(" ", indent)+"}")
	return "{", lines, false
}

func oneLineObject(attrs []attrValue) (string, bool) {
	parts := make([]string, 0, len(attrs))
	for _, attr := range attrs {
		if len(attr.comments) > 0 {
			return "", false
		}
		line, ok := attr.value.(lineValue)
		if !ok {
			return "", false
		}
		parts = append(parts, keyName(attr.name)+" = "+line.text)
	}
	return "{ " + strings.Join(parts, ", ") + " }", true
}

func keyName(name string) string {
	if hclIdent.MatchString(name) {
		return name
	}
	return quoteHCL(name)
}

func quoteHCL(s string) string {
	var b strings.Builder
	b.WriteByte('"')
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch c {
		case '\\', '"':
			b.WriteByte('\\')
			b.WriteByte(c)
		case '\n':
			b.WriteString(`\n`)
		case '\r':
			b.WriteString(`\r`)
		case '\t':
			b.WriteString(`\t`)
		case '$':
			if i+1 < len(s) && s[i+1] == '{' {
				b.WriteString("$${")
				i++
				continue
			}
			b.WriteByte(c)
		case '%':
			if i+1 < len(s) && s[i+1] == '{' {
				b.WriteString("%%{")
				i++
				continue
			}
			b.WriteByte(c)
		default:
			if c < 0x20 {
				fmt.Fprintf(&b, `\u%04x`, c)
				continue
			}
			b.WriteByte(c)
		}
	}
	b.WriteByte('"')
	return b.String()
}
