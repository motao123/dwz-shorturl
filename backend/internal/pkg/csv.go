package pkg

import "strings"

// CSVGuardPrefix neutralises CSV formula injection: a field whose first
// character is =, +, -, @ (or tab / CR) is prefixed with a single quote so
// spreadsheet apps treat it as text instead of executing a formula.
//
// It only prefixes — it does not escape double quotes — so it composes with
// encoding/csv (which quotes on its own) as well as with hand-built rows that
// wrap the field in quotes.
func CSVGuardPrefix(v string) string {
	if v == "" {
		return v
	}
	switch v[0] {
	case '=', '+', '-', '@', '\t', '\r':
		return "'" + v
	}
	return v
}

// CSVSafeCell is CSVGuardPrefix plus RFC 4180 quote escaping, for hand-built
// rows that write the value inside `"..."`.
//
// Every CSV export must go through one of the two: the admin stats export, the
// audit export and the two short-link exports each had their own quoting logic
// and only two of them guarded against formulas (F7).
func CSVSafeCell(v string) string {
	return CSVGuardPrefix(strings.ReplaceAll(v, `"`, `""`))
}
