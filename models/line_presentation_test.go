package models

import (
	"strings"
	"testing"
)

const testLinePresentations = `line_number,company,colour,text_colour
IC5,,a70d17,ffffff
IC23,NS,ED1064,000000
IC23,Blauwnet K,#ef403d,000000
`

func TestLoadLinePresentations(t *testing.T) {
	count, err := LoadLinePresentations(strings.NewReader(testLinePresentations))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if count != 3 {
		t.Errorf("expected 3 lines, got %d", count)
	}

	tests := []struct {
		company, line string
		expected      LinePresentation
	}{
		{"NS", "IC5", LinePresentation{"a70d17", "ffffff"}},
		{"", "ic5", LinePresentation{"a70d17", "ffffff"}},
		{"NS", "IC23", LinePresentation{"ed1064", "000000"}},
		{"BLAUWNET K", "IC23", LinePresentation{"ef403d", "000000"}},
		{"Blauwnet A", "IC23", LinePresentation{}},
		{"NS", "XYZ1", LinePresentation{}},
		{"NS", "", LinePresentation{}},
	}

	for _, test := range tests {
		if result := GetLinePresentation(test.company, test.line); result != test.expected {
			t.Errorf("GetLinePresentation(%q, %q) = %v; expected %v", test.company, test.line, result, test.expected)
		}
	}
}

func TestLoadLinePresentationsMissingColumn(t *testing.T) {
	_, err := LoadLinePresentations(strings.NewReader("line_number,company,colour\nIC5,,a70d17\n"))
	if err == nil {
		t.Error("expected an error for a missing text_colour column")
	}
}

func TestGetLinePresentationNotLoaded(t *testing.T) {
	linePresentations = map[linePresentationKey]LinePresentation{}

	if result := GetLinePresentation("NS", "IC5"); result != (LinePresentation{}) {
		t.Errorf("expected empty presentation, got %v", result)
	}
}
