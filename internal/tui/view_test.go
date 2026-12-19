package tui

import (
	"strings"
	"testing"

	"github.com/calghar/gas-cli/internal/config"
)

func TestHeaderAndFooterShowVersion(t *testing.T) {
	m := model{
		cfg:     &config.Config{Profiles: map[string]*config.Profile{}},
		version: "2.1.0",
	}
	header := m.buildHeaderText()
	if !strings.Contains(header, "gas-cli v2.1.0") {
		t.Fatalf("header = %q, want version", header)
	}
	footer := m.buildFooterText()
	if !strings.Contains(footer, "gas-cli v2.1.0") {
		t.Fatalf("footer = %q, want version", footer)
	}
	m.width = 120
	m.height = 40
	view := m.View()
	if !strings.Contains(view, "v2.1.0") {
		t.Fatalf("view does not contain version:\n%s", view)
	}
}
