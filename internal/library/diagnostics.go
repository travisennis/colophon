package library

import (
	"context"
	"errors"
	"os"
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
	Files  []Diagnostic `json:"files"`
	Totals CheckTotals  `json:"totals"`
}

// Check inspects each top-level EPUB candidate under dir without starting a
// server. It distinguishes recoverable per-file warnings from fatal package
// errors and reports totals. Relative names only are included in the report.
func Check(dir string) (CheckReport, error) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return CheckReport{}, err
	}
	defer root.Close()

	names, err := candidateNamesContext(context.Background(), root)
	if err != nil {
		return CheckReport{}, err
	}
	report := CheckReport{Files: make([]Diagnostic, 0, len(names))}
	for _, name := range names {
		_, warnings, err := inspectCandidate(root, name)
		if errors.Is(err, errSkipped) {
			continue
		}
		report.Totals.Files++
		if errors.Is(err, errPlaceholder) {
			report.Totals.Unavailable++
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
