package web

import (
	jsonv1 "encoding/json"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
	"io"
)

// pageJSON writes nil slices and maps as [] and {}, keeps v1's `omitempty`, sorts map keys so an unchanged board
// encodes the same, and tolerates invalid UTF-8 from transcripts.
var pageJSON = json.JoinOptions( //nolint:gochecknoglobals // one immutable option set
	json.Deterministic(true),
	jsontext.AllowInvalidUTF8(true),
	jsonv1.OmitEmptyWithLegacySemantics(true),
)

// encode is v as the page reads it.
func encode(v any) ([]byte, error) {
	b, err := json.Marshal(v, pageJSON)
	if err != nil {
		return nil, fmt.Errorf("encode %T: %w", v, err)
	}

	return b, nil
}

// encodeTo writes v as the page reads it.
func encodeTo(w io.Writer, v any) error {
	err := json.MarshalWrite(w, v, pageJSON)
	if err != nil {
		return fmt.Errorf("encode %T: %w", v, err)
	}

	return nil
}
