package main

import (
	"strings"
	"testing"
)

func TestCheckReadOnlySQLAllows(t *testing.T) {
	allowed := []string{
		"SELECT 1",
		"select * from transaction.inbound",
		"  SELECT 1;  ",
		"-- count payments\nSELECT count(*) FROM transaction.inbound",
		"/* report */ SELECT 1",
		"WITH x AS (SELECT 1) SELECT * FROM x",
		"SHOW server_version",
		"VALUES (1), (2)",
		"TABLE merchants.accounts",
	}
	for _, sql := range allowed {
		if _, err := checkReadOnlySQL(sql); err != nil {
			t.Errorf("checkReadOnlySQL(%q) refused: %v", sql, err)
		}
	}
}

func TestCheckReadOnlySQLRefuses(t *testing.T) {
	refused := map[string]string{
		"DELETE FROM transaction.inbound":                  "DELETE",
		"update merchants.balances set active_balance = 0": "UPDATE",
		"INSERT INTO summary.settle_histories VALUES (1)":  "INSERT",
		"DROP TABLE vendor_xendit.logs_callback":           "DROP",
		"EXPLAIN ANALYZE SELECT 1":                         "EXPLAIN",
		"SELECT 1; DROP TABLE vendors":                     "one statement",
		"/* x */ TRUNCATE transaction.inbound":             "TRUNCATE",
		"":                                                 "empty",
		"-- only a comment":                                "no statement",
	}
	for sql, want := range refused {
		_, err := checkReadOnlySQL(sql)
		if err == nil {
			t.Errorf("checkReadOnlySQL(%q) allowed, want refusal", sql)
			continue
		}
		if !strings.Contains(err.Error(), want) && !strings.Contains(strings.ToLower(err.Error()), strings.ToLower(want)) {
			t.Errorf("checkReadOnlySQL(%q) error %q does not mention %q", sql, err, want)
		}
	}
}

func TestFormatCell(t *testing.T) {
	if got := formatCell(nil); got != "NULL" {
		t.Errorf("nil = %q", got)
	}
	if got := formatCell([]byte("secret body")); got != "<11 bytes>" {
		t.Errorf("bytes = %q", got)
	}
	if got := formatCell("a\nb"); got != `a\nb` {
		t.Errorf("newline = %q", got)
	}
	long := strings.Repeat("x", maxCellWidth+50)
	if got := formatCell(long); len([]rune(got)) != maxCellWidth+1 {
		t.Errorf("long cell not truncated: len=%d", len(got))
	}
}
