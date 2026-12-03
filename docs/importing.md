# Importing data

`POST /institutions/:id/import/csv` accepts a **CSV file or an Excel workbook (`.xlsx`)**. Send it as the `file` form field, or as the request body. The import is all-or-nothing and repeatable: running it twice creates no duplicates.

Excel files are read from the first worksheet that has content; the first row must be the header row.

## How your file is understood

- The delimiter (`,` `;` tab `|`) is detected.
- Column names are recognised in many spellings (`Teacher Name`, `Instructor`, `Faculty`). `GET /api/import/fields` lists what is understood.
- Workload comes from credit hours (`Theory Cr Hr`, `Lab Cr Hr`), or from `Periods Per Week` (with optional `Periods Per Session`), or both.
- Optional columns: `Strength`, `Department`, `Merge`, `Room`.

## Options

| Parameter | Effect |
|---|---|
| `dry_run=true` | Check everything, save nothing |
| `department=CS` | Import one department of a shared file |
| `period_minutes=90` | Convert credit hours: 3 credits is 2 sessions of 90 minutes; 1 lab credit is one 3-hour session |
| `map=code:Paper&map=class:Cohort` | Map unfamiliar headers yourself (repeat the parameter) |
| `use_ai=true` | Let the AI helper guess unfamiliar headers |

`POST .../import/csv/columns` shows what would be matched without importing.

## Samples

The `examples/` folder has `sample.csv`, `school.csv` and `university.csv` to start from.
