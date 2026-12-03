package email

import (
	"regexp"
	"strings"
)

// markdownEscaper escapes the characters that would otherwise start Markdown markup
// (emphasis, links, raw HTML) inside a link text.
var markdownEscaper = strings.NewReplacer(
	`\`, `\\`, "_", `\_`, "*", `\*`, "[", `\[`, "]", `\]`,
	"<", `\<`, ">", `\>`, "`", "\\`",
)

// mailtoURLEscaper keeps a link destination intact: blackfriday ends it at a space or ")".
var mailtoURLEscaper = strings.NewReplacer(" ", "%20", "(", "%28", ")", "%29", "<", "%3C", ">", "%3E")

// MarkdownMailto renders an e-mail address as a Markdown mailto link. Use it in the mail
// templates instead of "<address>": blackfriday only turns <address> into a link for
// addresses it recognises; one with an underscore, an umlaut or a space stays a raw
// HTML tag, and mail clients hide it, so the address disappears from the HTML part.
func MarkdownMailto(address string) string {
	address = strings.TrimSpace(address)
	if address == "" {
		return ""
	}
	return "[" + markdownEscaper.Replace(address) + "](mailto:" + mailtoURLEscaper.Replace(address) + ")"
}

var (
	mailtoLinkRe     = regexp.MustCompile(`\[((?:\\.|[^\]\\])*)\]\(mailto:[^)]*\)`)
	markdownEscapeRe = regexp.MustCompile(`\\(.)`)
)

// plainMailtoLinks turns the links MarkdownMailto produces back into "<address>" for the
// plain-text part of a mail.
func plainMailtoLinks(md []byte) []byte {
	return mailtoLinkRe.ReplaceAllFunc(md, func(m []byte) []byte {
		text := mailtoLinkRe.FindSubmatch(m)[1]
		return append(append([]byte("<"), markdownEscapeRe.ReplaceAll(text, []byte("$1"))...), '>')
	})
}
