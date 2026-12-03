package service

import (
	"bytes"
	"testing"

	"github.com/xuri/excelize/v2"
)

func TestReadCSVAcceptsXLSX(t *testing.T) {
	f := excelize.NewFile()
	for cell, v := range map[string]string{"A1": "Teacher", "B1": "Subject", "A2": "Ms Khan", "B2": "Math"} {
		if err := f.SetCellValue("Sheet1", cell, v); err != nil {
			t.Fatal(err)
		}
	}
	buf, err := f.WriteToBuffer()
	if err != nil {
		t.Fatal(err)
	}
	rows, err := readCSV(bytes.NewReader(buf.Bytes()))
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 2 || rows[0][0] != "Teacher" || rows[1][1] != "Math" {
		t.Fatalf("unexpected rows: %v", rows)
	}
}
