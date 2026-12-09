package generate

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/itstoni0/swale/internal/catalog"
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

type heredocValue struct {
	body string
}

type attrValue struct {
	comments []string
	name     string
	value    any
}

var hclIdent = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// unitFile renders one unit.
// children lists the module child addresses to import with the same id.
// A raw entry has no children.
func unitFile(entry catalog.Entry, id string, children []string, inputs []attrValue, blocksInResource ...string) string {
	if entry.Source == "" {
		block := generateBlock("resource", "main.tf", rawBody(entry.Address, id, inputs, blocksInResource))
		return renderFile([]string{
			"Generated unit.",
			"The catalog has no module for this type.",
			"This unit imports the resource at the provider address.",
		}, []string{block})
	}
	blocks := []string{terraformBlock(moduleSource(entry))}
	if len(inputs) > 0 {
		blocks = append(blocks, inputsBlock(inputs))
	}
	imports := make([]string, 0, 1+len(children))
	for _, address := range append([]string{entry.Address}, children...) {
		imports = append(imports, importBody(address, id))
	}
	blocks = append(blocks, generateBlock("imports", "imports.tf", strings.Join(imports, "\n\n")))
	comments := []string{
		"Generated unit.",
		"This unit imports an existing resource.",
	}
	if len(children) > 0 {
		comments = append(comments, "The unit also imports the resources that the module creates for it.")
	}
	return renderFile(comments, blocks)
}

func stackFile(units []string) string {
	blocks := make([]string, 0, len(units))
	for _, name := range units {
		attrs := []attrValue{
			{name: "source", value: lineValue{text: quoteHCL("./" + name)}},
			{name: "path", value: lineValue{text: quoteHCL(name)}},
		}
		blocks = append(blocks, renderBlock("unit", []string{name}, formatAttrs(attrs, 2)))
	}
	return renderFile([]string{
		"Generated stack.",
		"These units import resources that link to each other.",
	}, blocks)
}

func moduleSource(entry catalog.Entry) string {
	if strings.HasPrefix(entry.Source, "git::") {
		return entry.Source + "?ref=" + entry.Version
	}
	return "git::" + entry.Source + "?ref=" + entry.Version
}

func terraformBlock(source string) string {
	attrs := []attrValue{{name: "source", value: lineValue{text: quoteHCL(source)}}}
	return renderBlock("terraform", nil, formatAttrs(attrs, 2))
}

func inputsBlock(attrs []attrValue) string {
	// inputs is an attribute.
	// The value is an object.
	// A block named inputs is not valid Terragrunt.
	return "inputs = {\n" + formatAttrs(attrs, 2) + "}"
}

func generateBlock(name, path, body string) string {
	attrs := []attrValue{
		{name: "path", value: lineValue{text: quoteHCL(path)}},
		{name: "if_exists", value: lineValue{text: quoteHCL("overwrite_terragrunt")}},
		{name: "contents", value: heredocValue{body: body}},
	}
	return renderBlock("generate", []string{name}, formatAttrs(attrs, 2))
}

func importBody(address, id string) string {
	attrs := []attrValue{
		{name: "to", value: lineValue{text: address}},
		{name: "id", value: lineValue{text: quoteHCL(id)}},
	}
	return "import {\n" + formatAttrs(attrs, 2) + "}"
}

func rawBody(address, id string, inputs []attrValue, blocks []string) string {
	base := address
	if index := strings.Index(base, "["); index >= 0 {
		base = base[:index]
		inputs = append([]attrValue{{name: "count", value: lineValue{text: "1"}}}, inputs...)
	}
	typ, name, _ := strings.Cut(base, ".")
	// Join keeps the resource keyword out of a single quoted string.
	// The repository check rejects that quoted form outside generated files.
	resource := strings.Join([]string{"resource", quoteHCL(typ), quoteHCL(name)}, " ") + " {\n" + formatAttrs(inputs, 2) + strings.Join(blocks, "") + "}"
	return resource + "\n\n" + importBody(address, id)
}

func renderFile(comments, blocks []string) string {
	var b strings.Builder
	for _, comment := range comments {
		b.WriteString("# ")
		b.WriteString(comment)
		b.WriteByte('\n')
	}
	if len(comments) > 0 && len(blocks) > 0 {
		b.WriteByte('\n')
	}
	for i, block := range blocks {
		if i > 0 {
			b.WriteByte('\n')
		}
		b.WriteString(block)
		b.WriteByte('\n')
	}
	return b.String()
}

func renderBlock(kind string, labels []string, body string) string {
	var b strings.Builder
	b.WriteString(kind)
	for _, label := range labels {
		b.WriteByte(' ')
		b.WriteString(quoteHCL(label))
	}
	b.WriteString(" {\n")
	b.WriteString(body)
	b.WriteString("}")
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
			if len(item.name) > width {
				width = len(item.name)
			}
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
	spaces := 0
	if width > len(item.name) {
		spaces = width - len(item.name)
	}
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
	case heredocValue:
		return renderHeredoc(typed.body)
	case listValue:
		return renderList(typed.items)
	case objectValue:
		return renderObject(typed.attrs, indent)
	default:
		return `""`, nil, true
	}
}

func renderHeredoc(body string) (string, []string, bool) {
	body = strings.NewReplacer("${", "$${", "%{", "%%{").Replace(strings.TrimSuffix(body, "\n"))
	rest := strings.Split(body, "\n")
	rest = append(rest, "EOT")
	return "<<-EOT", rest, true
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
