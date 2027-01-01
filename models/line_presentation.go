package models

import (
	"encoding/csv"
	"fmt"
	"io"
	"os"
	"strings"
)

// LinePresentation describes how a line is presented to passengers
// (Transmodel PRESENTATION). Colours are hex RGB values without '#'.
type LinePresentation struct {
	Colour     string
	TextColour string
}

type linePresentationKey struct {
	company    string
	lineNumber string
}

// linePresentations maps (company, line number) to the presentation of a line.
// An empty company matches lines of every company.
var linePresentations = map[linePresentationKey]LinePresentation{}

// GetLinePresentation returns the presentation of a line operated by the given company.
// A company-specific entry takes precedence over an entry without a company.
// An empty LinePresentation is returned when the line is unknown.
func GetLinePresentation(company, lineNumber string) LinePresentation {
	lineNumber = normalizeLinePresentationValue(lineNumber)
	if lineNumber == "" {
		return LinePresentation{}
	}

	company = normalizeLinePresentationValue(company)

	if presentation, ok := linePresentations[linePresentationKey{company, lineNumber}]; ok {
		return presentation
	}

	return linePresentations[linePresentationKey{"", lineNumber}]
}

// LoadLinePresentationsFile reads line presentations from a CSV file,
// replacing all previously loaded presentations. It returns the number of lines loaded.
func LoadLinePresentationsFile(path string) (int, error) {
	file, err := os.Open(path)
	if err != nil {
		return 0, err
	}
	defer file.Close()

	return LoadLinePresentations(file)
}

// LoadLinePresentations reads line presentations in CSV format, replacing all
// previously loaded presentations. The first row is a header with the columns
// line_number, colour and text_colour, and optionally company.
// It returns the number of lines loaded.
func LoadLinePresentations(reader io.Reader) (int, error) {
	csvReader := csv.NewReader(reader)
	csvReader.TrimLeadingSpace = true

	header, err := csvReader.Read()
	if err != nil {
		return 0, fmt.Errorf("reading header: %w", err)
	}

	columns := map[string]int{}
	for index, name := range header {
		columns[strings.ToLower(strings.TrimSpace(name))] = index
	}

	for _, required := range []string{"line_number", "colour", "text_colour"} {
		if _, ok := columns[required]; !ok {
			return 0, fmt.Errorf("missing column %q", required)
		}
	}

	field := func(record []string, column string) string {
		index, ok := columns[column]
		if !ok || index >= len(record) {
			return ""
		}
		return record[index]
	}

	presentations := map[linePresentationKey]LinePresentation{}

	for {
		record, err := csvReader.Read()
		if err == io.EOF {
			break
		}
		if err != nil {
			return 0, err
		}

		lineNumber := normalizeLinePresentationValue(field(record, "line_number"))
		if lineNumber == "" {
			continue
		}

		key := linePresentationKey{normalizeLinePresentationValue(field(record, "company")), lineNumber}
		presentations[key] = LinePresentation{
			Colour:     normalizeColour(field(record, "colour")),
			TextColour: normalizeColour(field(record, "text_colour")),
		}
	}

	linePresentations = presentations

	return len(presentations), nil
}

func normalizeLinePresentationValue(value string) string {
	return strings.ToUpper(strings.TrimSpace(value))
}

func normalizeColour(colour string) string {
	return strings.ToLower(strings.TrimPrefix(strings.TrimSpace(colour), "#"))
}
