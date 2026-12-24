package brief

import (
	"fmt"
	"strings"
)

// Markdown returns the page as Markdown.
func (p Page) Markdown() string {
	var w writer
	w.line("# Stack context")
	w.about(p.Notice)
	w.line("\n## Purpose\n\n" + intentText(p.Purpose))

	w.line("\n## Inventory: " + strings.ToUpper(p.Inventory.State))
	w.about(p.Inventory.About)
	if len(p.Cut) > 0 {
		w.line(fmt.Sprintf("\nThis page is not complete. The size limit of %d bytes cut these parts: %s. Each part names the command that shows all of it.", MaxBytes, strings.Join(p.Cut, "; ")))
	}
	writeList(&w, "", p.Inventory.Scopes, func(_ int, s Scope) string {
		return fmt.Sprintf("- %s: %d managed, %d unmanaged, %d unknown", s.text(), s.Managed, s.Unmanaged, s.Unknown)
	})

	writeList(&w, "Protected addresses", p.Protected, func(_ int, a Protected) string {
		line := "- " + intentText(a.Address) + ": " + intentText(a.Reason)
		if a.LiveOfType != nil {
			line += fmt.Sprintf(" (live resources of this type: %d)", *a.LiveOfType)
		}
		return line
	})
	writeList(&w, "Rules for a change", p.Rules, func(i int, rule string) string {
		return fmt.Sprintf("%d. %s", i+1, intentText(rule))
	})
	writeResources(&w, "Unmanaged resources", p.Unmanaged)
	writeResources(&w, "Resources with an unknown status", p.Unknown)
	writeResources(&w, "Managed resources", p.Managed)
	writeList(&w, "Last changes in the ledger", p.Requests, func(_ int, r Request) string {
		line := fmt.Sprintf("- %s: change %s, ticket %s, asked by %s, approved by %s, commit %s, apply %s. Reason: %s", r.Time, data(r.ID), data(r.Ticket), data(r.Requester), data(r.Approver), data(r.Commit), data(r.Apply), data(r.Reason))
		if len(r.Resources) > 0 {
			line += ". Resources: " + data(r.Resources...)
		}
		if r.MoreResources > 0 {
			line += fmt.Sprintf(" and %d more", r.MoreResources)
		}
		return line
	})
	writeList(&w, "Last changes that a scan saw", p.Seen, func(_ int, c Change) string {
		return fmt.Sprintf("- %s: %s %s, version %d, author %s, reason %s", c.Time, c.Action, data(c.ID), c.Version, data(c.Author), data(c.Reason))
	})

	w.line("\n## Steps of a change")
	for i, s := range p.Steps {
		w.line(fmt.Sprintf("\n### %d. %s", i+1, s.Title))
		w.about(s.Text)
		if len(s.Commands) > 0 {
			w.line("\n```sh\n" + strings.Join(s.Commands, "\n") + "\n```")
		}
	}
	return w.String()
}

type writer struct{ strings.Builder }

func (w *writer) line(text string) { w.WriteString(text + "\n") }

// about writes a paragraph with one sentence group on each line.
func (w *writer) about(lines []string) { w.line("\n" + strings.Join(lines, "\n")) }

// writeList writes one part of the page.
// When items are missing, writeList tells how many and names the command that shows all of them.
func writeList[T any](w *writer, title string, l List[T], item func(int, T) string) {
	if title != "" {
		w.line("\n## " + title)
	}
	w.about(l.About)
	switch {
	case l.Total == 0:
		w.line("\nNone.")
	case len(l.Items) < l.Total:
		w.line(fmt.Sprintf("\nThis page shows %d of %d. This command shows all: %s", len(l.Items), l.Total, intentText(l.Command)))
	}
	if len(l.Items) > 0 {
		w.line("")
	}
	for i, it := range l.Items {
		w.line(item(i, it))
	}
}

// writeResources writes a list of resources with one line for each new place.
func writeResources(w *writer, title string, l List[Resource]) {
	writeList(w, title, l, func(i int, r Resource) string {
		line := ""
		if i == 0 || l.Items[i-1].Place != r.Place {
			if i > 0 {
				line = "\n"
			}
			line += r.text() + ":\n\n"
		}
		line += "- " + data(r.ID)
		if r.Name != "" {
			line += ", name " + data(r.Name)
		}
		return line
	})
}

// text names the place.
func (p Place) text() string {
	account, region := " not recorded", ", no Region"
	if p.Account != "" {
		account = " " + data(p.Account)
	}
	if p.Region != "" {
		region = ", Region " + data(p.Region)
	}
	return p.Cloud + account + region
}

// data shows texts that other people can write, each one as inline code.
// A text cannot end its inline code, because data replaces each backtick with its code.
func data(texts ...string) string {
	out := make([]string, len(texts))
	for i, text := range texts {
		out[i] = "`" + strings.ReplaceAll(text, "`", `\u{60}`) + "`"
	}
	return strings.Join(out, ", ")
}

// intentText shows a text of the intent file or a command as inline code and keeps its backticks.
// The fence is longer than each run of backticks in the text.
func intentText(text string) string {
	fence := "`"
	for strings.Contains(text, fence) {
		fence += "`"
	}
	if fence == "`" {
		return fence + text + fence
	}
	return fence + " " + text + " " + fence
}
