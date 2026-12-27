package ui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDocsLogoMatchesTheEmbeddedMark(t *testing.T) {
	docs, err := os.ReadFile(filepath.Join("..", "docs", "logo.svg"))
	if err != nil {
		t.Fatal(err)
	}
	if string(docs) != logoSVG {
		t.Fatal("docs/logo.svg and ui/logo.svg must stay the same")
	}
	if !strings.Contains(logoSVG, `d="M11 19h4l3-5 3 8 2-3h3"`) {
		t.Fatal("the pulse path is missing")
	}
	if !strings.Contains(logoSVG, "#f97316") {
		t.Fatal("the orange case colour is missing")
	}
	if !strings.Contains(logoSVG, "prefers-color-scheme: dark") {
		t.Fatal("the mark has no dark-mode colours")
	}
	if !strings.Contains(string(Logo), `d="M11 19h4l3-5 3 8 2-3h3"`) {
		t.Fatal("the inlined page logo lost the pulse path")
	}
}
