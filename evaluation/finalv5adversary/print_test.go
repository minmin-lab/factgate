package finalv5adversary

import (
	"os"
	"testing"
)

// TestPrintInformedGrid writes the E6 grid as Markdown when
// FINALV5_ADVERSARY_PRINT is set (FINALV5_ADVERSARY_PRINT=large adds the
// 4,000,000-row default-route cells).
func TestPrintInformedGrid(t *testing.T) {
	mode := os.Getenv("FINALV5_ADVERSARY_PRINT")
	if mode == "" {
		t.Skip("set FINALV5_ADVERSARY_PRINT=1 (or =large) to print the E6 grid")
	}
	cells, err := InformedGrid(mode == "large")
	if err != nil {
		t.Fatal(err)
	}
	os.Stdout.WriteString(FormatGridMarkdown(cells))
}
