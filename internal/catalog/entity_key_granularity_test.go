package catalog

import (
	"errors"
	"os"
	"strings"
	"testing"
)

func TestEntityKeyGranularity(t *testing.T) {
	data, err := os.ReadFile("../../config/catalog.yaml")
	if err != nil {
		t.Fatalf("read repository catalog: %v", err)
	}
	valid := string(data)
	const anchor = "    snapshot_publication: expense-detail-v1\n"
	if !strings.Contains(valid, anchor) {
		t.Fatal("fixture no longer binds a product to expense-detail-v1")
	}
	// Several products may share the publication; the first one gets the line.
	with := func(line string) []byte { return []byte(strings.Replace(valid, anchor, anchor+line, 1)) }

	parsed, err := Parse(data)
	if err != nil {
		t.Fatal(err)
	}
	for _, product := range parsed.Products {
		if product.BlockEntityKey() {
			t.Fatalf("product %s is per block without saying so", product.Name)
		}
	}

	block, err := Parse(with("    entity_key_granularity: block\n"))
	if err != nil {
		t.Fatalf("a published product may declare block granularity: %v", err)
	}
	declared := 0
	for _, product := range block.Products {
		if product.BlockEntityKey() {
			declared++
			if product.SnapshotPublication != "expense-detail-v1" {
				t.Fatalf("the declaration landed on %s", product.Name)
			}
		}
	}
	if declared != 1 {
		t.Fatalf("%d products are per block, want 1", declared)
	}
	if block.SHA256 == parsed.SHA256 {
		t.Fatal("the declaration is not part of the Catalog digest a task is bound to")
	}

	if _, err := Parse(with("    entity_key_granularity: row\n")); err != nil {
		t.Fatalf("row is the explicit default: %v", err)
	}
	if _, err := Parse(with("    entity_key_granularity: cell\n")); !errors.Is(err, ErrInvalidCatalog) {
		t.Fatalf("Parse error = %v, want ErrInvalidCatalog for an unknown granularity", err)
	}
}

// Block granularity is answered only under the V5 ordinal program, so a
// Catalog whose (single, ordinal) route profile is anything else is refused
// with the declaration named. Every other problem the switch to V4 causes is
// present with and without the declaration; only this one is specific to it.
func TestEntityKeyGranularityBlockRequiresV5Routes(t *testing.T) {
	data, err := os.ReadFile("../../config/catalog.yaml")
	if err != nil {
		t.Fatalf("read repository catalog: %v", err)
	}
	const anchor = "    snapshot_publication: expense-detail-v1\n"
	const v5 = "exposure_profile_version: taskgate-exposure-v5"
	if !strings.Contains(string(data), v5) {
		t.Fatal("fixture no longer uses the V5 exposure profile")
	}
	v4 := strings.ReplaceAll(string(data), v5, "exposure_profile_version: taskgate-exposure-v4")
	block := func(text string) []byte {
		return []byte(strings.Replace(text, anchor, anchor+"    entity_key_granularity: block\n", 1))
	}
	const path = ".entity_key_granularity"

	if _, err := Parse(block(string(data))); err != nil {
		t.Fatalf("a block product under V5 routes must parse: %v", err)
	}
	_, rowErr := Parse([]byte(v4))
	if rowErr != nil && strings.Contains(rowErr.Error(), path) {
		t.Fatalf("a row-granularity Catalog is refused for granularity: %v", rowErr)
	}
	_, blockErr := Parse(block(v4))
	if !errors.Is(blockErr, ErrInvalidCatalog) || !strings.Contains(blockErr.Error(), path) ||
		!strings.Contains(blockErr.Error(), "taskgate-exposure-v5") {
		t.Fatalf("Parse error = %v, want the block declaration refused outside V5", blockErr)
	}
}
