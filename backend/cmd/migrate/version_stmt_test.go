package main

import (
	"strings"
	"testing"
)

// The version-table statements are the only SQL this tool writes without going
// through a migration file. They must stay constants: a concatenated version
// key is exactly the "SQL built from a string" shape the scanner flags, and the
// key is caller-influenced (it comes from a file name on disk).
func TestVersionStatementsAreParameterised(t *testing.T) {
	for name, stmt := range map[string]string{
		"createVersionTableStmt": createVersionTableStmt,
		"insertVersionStmt":      insertVersionStmt,
	} {
		if strings.Contains(stmt, "+") {
			t.Fatalf("%s looks concatenated: %q", name, stmt)
		}
		if strings.Contains(stmt, "%s") || strings.Contains(stmt, "%v") {
			t.Fatalf("%s looks like a format string: %q", name, stmt)
		}
	}
	if !strings.Contains(insertVersionStmt, "?") {
		t.Fatalf("insertVersionStmt must bind the version, got %q", insertVersionStmt)
	}
	if !strings.Contains(insertVersionStmt, "ON DUPLICATE KEY UPDATE") {
		t.Fatalf("insertVersionStmt must stay idempotent, got %q", insertVersionStmt)
	}
	if strings.Contains(createVersionTableStmt, "?") {
		t.Fatalf("DDL cannot take a placeholder; it must be fully constant: %q", createVersionTableStmt)
	}
}

// The DDL has to keep describing the same table the rest of the tool reads.
func TestCreateVersionTableShape(t *testing.T) {
	for _, col := range []string{"version", "applied_at"} {
		if !strings.Contains(createVersionTableStmt, col) {
			t.Fatalf("createVersionTableStmt is missing %q: %q", col, createVersionTableStmt)
		}
	}
	if !strings.Contains(createVersionTableStmt, "schema_migrations") {
		t.Fatalf("createVersionTableStmt targets the wrong table: %q", createVersionTableStmt)
	}
}
