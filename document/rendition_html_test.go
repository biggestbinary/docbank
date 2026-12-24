package document

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRenditionMarkdownFromHTMLKeepsTextAndDropsActiveContent(t *testing.T) {
	source := `<!DOCTYPE html><html><head><title>hidden title</title><style>.x{background:url(http://example.test/a.png)}</style>` +
		`<script>var secret = "never";</script></head><body>` +
		`<h1>Synthetic &amp; page</h1><p>First <b>bold</b> paragraph.</p>` +
		`<img src="http://example.test/pixel.gif" alt="logo text"><script src="https://example.test/x.js"></script>` +
		`<iframe src="https://example.test/frame">frame fallback</iframe><form><input value="typed"></form>` +
		`<ul><li>one</li><li>two</li></ul><table><tr><th>k</th><td>v</td></tr></table><!-- comment --></body></html>`
	text, err := RenditionMarkdownFromHTML([]byte(source), 10_000)
	require.NoError(t, err)
	for _, want := range []string{`# Synthetic \& page`, `First bold paragraph\.`, "logo text", "- one", "- two"} {
		assert.Contains(t, text, want)
	}
	for _, banned := range []string{"hidden title", "secret", "example.test/pixel", "example.test/x.js", "frame fallback", "typed", "comment", "background"} {
		assert.NotContains(t, text, banned)
	}
}

func TestRenditionMarkdownFromHTMLToleratesFragmentsAndImplicitHead(t *testing.T) {
	text, err := RenditionMarkdownFromHTML([]byte(`<head><title>t</title><body><p>kept<br>second`), 1000)
	require.NoError(t, err)
	assert.Contains(t, text, "kept")
	assert.Contains(t, text, "second")
	assert.NotContains(t, text, "t\n")
}

func TestRenditionMarkdownFromHTMLRejectsUnsafeOrOversizedInput(t *testing.T) {
	_, err := RenditionMarkdownFromHTML([]byte("<p>bad \xff</p>"), 100)
	require.Error(t, err)
	_, err = RenditionMarkdownFromHTML([]byte("<p>nul\x00</p>"), 100)
	require.Error(t, err)
	_, err = RenditionMarkdownFromHTML([]byte("<p>"+strings.Repeat("word ", 1000)+"</p>"), 50)
	require.ErrorIs(t, err, ErrRenditionXHTMLBudget)
	_, err = RenditionMarkdownFromHTML([]byte(strings.Repeat("<div>", 1000)+"x"), 1000)
	require.ErrorIs(t, err, ErrRenditionXHTMLBudget)
}

func TestRenditionMarkdownFromHTMLCountsRealNestingNotImpliedSiblings(t *testing.T) {
	for name, source := range map[string]string{
		"unclosed paragraphs":  strings.Repeat("<p>text ", 600),
		"unclosed list items":  "<ul>" + strings.Repeat("<li>item ", 600) + "</ul>",
		"unclosed table cells": "<table><tr>" + strings.Repeat("<td>cell ", 600) + "</tr></table>",
		"unclosed table rows":  "<table>" + strings.Repeat("<tr><td>cell ", 600) + "</table>",
	} {
		t.Run(name, func(t *testing.T) {
			text, err := RenditionMarkdownFromHTML([]byte(source), 1_000_000)
			require.NoError(t, err)
			assert.NotEmpty(t, text)
		})
	}
	_, err := RenditionMarkdownFromHTML([]byte(strings.Repeat("<div><span>", 200)+"x"), 1000)
	require.ErrorIs(t, err, ErrRenditionXHTMLBudget, "genuinely deep markup stays bounded")
	_, err = RenditionMarkdownFromHTML([]byte(strings.Repeat("<ul><li>", 300)+"x"), 1000)
	require.ErrorIs(t, err, ErrRenditionXHTMLBudget, "nested lists stay bounded")
}

func TestRenditionMarkdownFromHTMLKeepsBodyTextWhenHeadAndBodyTagsAreOmitted(t *testing.T) {
	text, err := RenditionMarkdownFromHTML([]byte(`<html><head><title>Hidden</title><p>Visible text</p></html>`), 1000)
	require.NoError(t, err)
	assert.Contains(t, text, "Visible text")
	assert.NotContains(t, text, "Hidden")
}
