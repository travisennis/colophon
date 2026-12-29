package library

import (
	"context"
	"errors"
	"os"

	"github.com/travisennis/colophon/internal/bookagent"
)

// Diagnostic status values reported by Check.
const (
	StatusOK          = "ok"
	StatusWarning     = "warning"
	StatusError       = "error"
	StatusUnavailable = "unavailable"
)

// Diagnostic describes the result of inspecting one candidate file. Fatal
// package errors set Status to "error" and populate Error; recoverable issues
// leave the book usable and populate Warnings.
type Diagnostic struct {
	Name     string   `json:"name"`
	Status   string   `json:"status"`
	Fatal    bool     `json:"fatal,omitempty"`
	Error    string   `json:"error,omitempty"`
	Warnings []string `json:"warnings,omitempty"`
}

// CheckTotals summarizes a CheckReport.
type CheckTotals struct {
	Files       int `json:"files"`
	Books       int `json:"books"`
	Warnings    int `json:"warnings"`
	Errors      int `json:"errors"`
	Unavailable int `json:"unavailable,omitempty"`
}

// CheckReport is the deterministic offline diagnostics result for one root.
type CheckReport struct {
	Classifications *ClassificationTotals `json:"classifications,omitempty"`
	Files           []Diagnostic          `json:"files"`
	Totals          CheckTotals           `json:"totals"`
}

type ClassificationTotals struct {
	Matched   int `json:"matched"`
	Unmatched int `json:"unmatched"`
	Conflicts int `json:"conflicts"`
}

// Check inspects each top-level EPUB candidate under dir without starting a
// server. It distinguishes recoverable per-file warnings from fatal package
// errors and reports totals. Relative names only are included in the report.
func Check(dir string) (CheckReport, error) {
	return CheckWithCSV(dir, "")
}

// CheckWithCSV also validates a configured classification table, even if
// there are no EPUBs to match. Only aggregate counts include unmatched rows.
func CheckWithCSV(dir, path string) (CheckReport, error) {
	var table *bookagent.Table
	if path != "" {
		data, err := bookagent.Read(path)
		if err != nil {
			return CheckReport{}, err
		}
		table, err = bookagent.Parse(data)
		if err != nil {
			return CheckReport{}, err
		}
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return CheckReport{}, sanitizePathError(err)
	}
	defer func() { _ = root.Close() }()

	names, err := candidateNamesContext(context.Background(), root)
	if err != nil {
		return CheckReport{}, err
	}
	report := CheckReport{Files: make([]Diagnostic, 0, len(names))}
	if table != nil {
		report.Classifications = &ClassificationTotals{Unmatched: len(table.Rows)}
	}
	for _, name := range names {
		candidate, warnings, err := inspectCandidate(root, name)
		if errors.Is(err, errSkipped) {
			continue
		}
		report.Totals.Files++
		if errors.Is(err, errPlaceholder) {
			report.Totals.Unavailable++
			report.Totals.Warnings++
			report.Files = append(report.Files, Diagnostic{Name: name, Status: StatusUnavailable, Warnings: []string{err.Error()}})
			continue
		}
		if err != nil {
			report.Files = append(report.Files, Diagnostic{
				Name:   name,
				Status: StatusError,
				Fatal:  true,
				Error:  err.Error(),
			})
			report.Totals.Errors++
			continue
		}
		if table != nil {
			if c, ok := table.Rows[name]; ok {
				report.Classifications.Matched++
				report.Classifications.Unmatched--
				pub := Publication{PublicationDate: candidate.pub.PublicationDate, Series: candidate.pub.Series, Classification: &c}
				if conflicts := pub.Conflicts(); len(conflicts) > 0 {
					report.Classifications.Conflicts++
					warnings = append(warnings, conflicts...)
				}
			}
		}
		status := StatusOK
		if len(warnings) > 0 {
			status = StatusWarning
		}
		report.Files = append(report.Files, Diagnostic{
			Name:     name,
			Status:   status,
			Warnings: append([]string(nil), warnings...),
		})
		report.Totals.Books++
		report.Totals.Warnings += len(warnings)
	}
	return report, nil
}
