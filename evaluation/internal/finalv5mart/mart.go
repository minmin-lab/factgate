package finalv5mart

import (
	"fmt"
	"strings"

	"taskbound.local/agent-data-gateway/internal/snapshotbundle"
)

// Names of the mart-v1 dataset (sql/datasets/mart-v1-generate.sql). All
// generic: nothing here comes from a real mart.
const (
	SourceRelation = "mart.final_v5_mart_rows"
	StatusRelation = "mart.final_v5_mart_status"
	FrozenRelation = "reporting.final_v5_mart_frozen"
	BlockRelation  = "reporting.final_v5_mart_blocks"
	Product        = "final_v5_mart"
	FactNamespace  = "final_v5.mart"
	ScopeColumn    = "department"
	ScopeValue     = "dept_a"
	Placeholder    = "(blank)"
	SnapshotOwner  = "taskgate_snapshot_owner"
	GatewayReader  = "gateway_reader"
	// WideMeasures is the number of extra measure columns of the wide variant
	// (measure_4 .. measure_30), so the wide relation has 36 columns.
	WideMeasures         = 27
	textCollation        = "en_US.utf8"
	textCollationVersion = "2.36"
)

// Fields of the main (9-column) or wide (36-column) relation, in table order.
func Fields(wide bool) []Field {
	fields := []Field{
		{"order_month", "date"}, {"region", "text"}, {"channel", "text"}, {"account_type", "text"},
		{"segment", "text"}, {"department", "text"},
		{"measure_1", "bigint"}, {"measure_2", "numeric"}, {"measure_3", "bigint"},
	}
	if wide {
		for k := 4; k < 4+WideMeasures; k++ {
			kind := "numeric"
			if k%2 == 0 {
				kind = "bigint"
			}
			fields = append(fields, Field{fmt.Sprintf("measure_%d", k), kind})
		}
	}
	return fields
}

// DefaultSpec is the publication spec of mart-v1.
func DefaultSpec(wide bool) Spec {
	return Spec{
		SourceRelation: SourceRelation, FrozenRelation: FrozenRelation, BlockRelation: BlockRelation,
		Fields:      Fields(wide),
		RowKey:      []string{"order_month", "region", "channel", "account_type", "segment"},
		BlockKey:    []string{"order_month", "region", "channel", "account_type"},
		Scopes:      []string{ScopeColumn},
		Placeholder: Placeholder, Owner: SnapshotOwner, Reader: GatewayReader,
	}
}

// Arm identifies one measured configuration.
type Arm struct {
	Months int
	Grain  Grain
	Wide   bool
}

func (arm Arm) Width() string {
	if arm.Wide {
		return "wide"
	}
	return "narrow"
}

// ID is a stable name, e.g. "block-m4-narrow".
func (arm Arm) ID() string { return fmt.Sprintf("%s-m%d-%s", arm.Grain, arm.Months, arm.Width()) }

func (arm Arm) slug() string { return strings.ReplaceAll(arm.ID(), "-", "_") }

// PublicationName, Sidecar and Snapshot are the publication identity of the arm.
func (arm Arm) PublicationName() string { return "final-v5-mart-" + arm.ID() + "-v1" }
func (arm Arm) Sidecar() string         { return "taskgate_ordinal.final_v5_mart_" + arm.slug() + "_v1" }
func (arm Arm) Snapshot() string        { return "final-v5-mart-" + arm.ID() + "-2026-v1" }

// SnapshotInput is the snapshot-index compiler input of the arm. Every field
// appears twice, physical and with its canonical field id, as in the other
// final-v5 snapshot inputs.
func SnapshotInput(spec Spec, arm Arm, catalogSource, sourceID, schemaDigest string) (snapshotbundle.CompilerInput, error) {
	return SnapshotInputNamed(spec, arm.Grain, Names{Product: Product, Namespace: FactNamespace,
		Publication: arm.PublicationName(), Sidecar: arm.Sidecar(), Snapshot: arm.Snapshot()}, catalogSource, sourceID, schemaDigest)
}

// Names is the Catalog identity of one publication: the Product its
// canonical field ids belong to, its fact namespace, and its publication,
// sidecar and snapshot names.
type Names struct {
	Product, Namespace, Publication, Sidecar, Snapshot string
}

// SnapshotInputNamed is SnapshotInput for a publication of any Product (a
// tool publishing more than the one mart Product names each of them).
func SnapshotInputNamed(spec Spec, grain Grain, names Names, catalogSource, sourceID, schemaDigest string) (snapshotbundle.CompilerInput, error) {
	if err := spec.Validate(grain); err != nil {
		return snapshotbundle.CompilerInput{}, err
	}
	fields := make([]snapshotbundle.SnapshotField, 0, 2*len(spec.Fields))
	for _, field := range spec.Fields {
		physical := snapshotbundle.SnapshotField{Name: field.Name, SQLType: field.Type}
		if field.Type == "text" {
			physical.Collation, physical.CollationVersion = textCollation, textCollationVersion
		}
		canonical := physical
		canonical.CanonicalFieldID = names.Product + "." + field.Name
		fields = append(fields, physical, canonical)
	}
	return snapshotbundle.CompilerInput{
		Version: snapshotbundle.CompilerInputVersion, PublicationName: names.Publication,
		CatalogSource: catalogSource, SourceRelation: spec.PublicationSource(grain),
		OrdinalSidecar: names.Sidecar, EntityKeyFields: spec.Key(grain),
		Snapshot: snapshotbundle.SnapshotInput{SourceID: sourceID, SourceNamespace: names.Namespace,
			Snapshot: names.Snapshot, SchemaDigest: schemaDigest, Fields: fields},
	}, nil
}
