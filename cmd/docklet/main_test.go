package main

import (
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

func TestSetupBox(t *testing.T) {
	exp := time.Now().Add(time.Hour).In(time.UTC)
	box := setupBox("YFBT-B94H", exp)
	if !strings.Contains(box, "Setup code: YFBT-B94H") || !strings.Contains(box, exp.Format("15:04")+" UTC (in 1 hour)") {
		t.Fatalf("box:\n%s", box)
	}
	// Every row is as wide as the top border.
	rows := strings.Split(strings.Trim(box, "\n"), "\n")
	w := utf8.RuneCountInString(rows[0])
	for _, r := range rows {
		if utf8.RuneCountInString(r) != w {
			t.Fatalf("ragged box:\n%s", box)
		}
	}
	if untilText(45*time.Minute) != "45 minutes" || untilText(2*time.Hour) != "2 hours" {
		t.Fatal("untilText")
	}
}
