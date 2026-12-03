package service

import (
	"bytes"
	"fmt"
	"strings"

	"github.com/xuri/excelize/v2"
)

// isXLSX reports whether data is an Excel workbook (.xlsx is a ZIP archive).
func isXLSX(data []byte) bool {
	return bytes.HasPrefix(data, []byte("PK\x03\x04"))
}

// xlsxRows reads the first worksheet that has any content and returns its rows
// as text, exactly as the CSV reader would, so the rest of the importer does
// not care which of the two it was given.
func xlsxRows(data []byte) ([][]string, error) {
	f, err := excelize.OpenReader(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("cannot read the Excel file: %w", err)
	}
	defer f.Close()
	for _, sheet := range f.GetSheetList() {
		rows, err := f.GetRows(sheet)
		if err != nil {
			return nil, fmt.Errorf("cannot read sheet %q: %w", sheet, err)
		}
		var out [][]string
		for _, r := range rows {
			blank := true
			for i := range r {
				r[i] = strings.TrimSpace(r[i])
				if r[i] != "" {
					blank = false
				}
			}
			if !blank {
				out = append(out, r)
			}
		}
		if len(out) > 0 {
			return out, nil
		}
	}
	return nil, fmt.Errorf("the Excel file has no data")
}
