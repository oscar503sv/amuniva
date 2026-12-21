package portability

import (
	"bytes"
	"testing"
)

func TestCSVCell(t *testing.T) {
	for _, text := range []string{"=A1", "+1", "-1.20", "@SUM()", "\t=1", "\r=2", "\n=3"} {
		if csvCell(text) != "'"+text {
			t.Fatal("formula not escaped")
		}
	}
	n, err := new(snapshot).value("amount_minor", 0, int64(-120))
	if err != nil || csvCell(n) != "-1.20" || csvCell(nil) != "" {
		t.Fatal("decimal or null conversion")
	}
	if _, err := new(snapshot).value("amount_minor", 0, "-cmd"); err == nil {
		t.Fatal("untyped amount")
	}
}
func TestBudgetWriter(t *testing.T) {
	var buf bytes.Buffer
	w := budgetWriter{dst: &buf, left: 3}
	if _, err := w.Write([]byte("123")); err != nil {
		t.Fatal(err)
	}
	if _, err := w.Write([]byte("4")); err == nil || buf.Len() != 3 {
		t.Fatal("size limit ignored")
	}
}
