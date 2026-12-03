package email

import (
	"strings"
	"testing"
)

func TestMailtoSurvivesTheHTMLPart(t *testing.T) {
	r := New(nil, map[string]any{"mailto": MarkdownMailto, "jiraURL": func() string { return "" }}, nil)
	for _, addr := range []string{"a.b@hm.edu", "cao.ba_luong@hm.edu", "_x_@hm.edu", "bä.cao@hm.edu", "o'neil@hm.edu"} {
		text, html, err := r.RenderSource("t", "- Name (m) {{ mailto .A }}\n", false, map[string]string{"A": addr})
		if err != nil {
			t.Fatalf("%s: %v", addr, err)
		}
		if !strings.Contains(string(text), "- Name (m) <"+addr+">") {
			t.Errorf("%s: text part = %q", addr, text)
		}
		h := string(html)
		if !strings.Contains(h, `href="mailto:`) || strings.Contains(h, "<"+addr+">") || strings.Contains(h, "<em>") {
			t.Errorf("%s: html part has no proper mailto link: %s", addr, h)
		}
	}
	if MarkdownMailto("  ") != "" {
		t.Error("an empty address must render nothing")
	}
}
