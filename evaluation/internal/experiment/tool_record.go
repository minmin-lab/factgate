package experiment

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
)

// CanonicalToolRecord returns a tool record (grain, martload, mutation)
// exactly as it is retained in the raw JSONL -- encoding/json compacts an
// embedded json.RawMessage (and escapes <, >, &) every time a sample is
// marshalled -- and the SHA-256 of those bytes. The adapters embed and digest
// these bytes, so the publication-class validators, which digest the
// embedded record as retained, see the digest the adapter recorded. Before
// this, the adapters digested the tool's file bytes (indented, with a trailing
// newline) and every grain, martload and mutation sample of the np-reh-05
// rehearsal failed "record digest differs from the embedded record" once
// checked as publication evidence. The file bytes stay retained under
// tool-retained/ for provenance.
func CanonicalToolRecord(raw []byte) ([]byte, string, error) {
	if !json.Valid(raw) {
		return nil, "", errors.New("tool record is not valid JSON")
	}
	encoded, err := json.Marshal(json.RawMessage(raw))
	if err != nil {
		return nil, "", err
	}
	sum := sha256.Sum256(encoded)
	return encoded, hex.EncodeToString(sum[:]), nil
}
