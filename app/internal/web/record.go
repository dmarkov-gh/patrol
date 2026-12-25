package web

import "encoding/json/jsontext"

type (
	// RecordView is one row of a schema table: its columns in table order, the rows that reference it and the table's
	// owner feature; Links are the rows it leads to through no column of its own.
	RecordView struct {
		Table  string        `json:"table"`
		ID     string        `json:"id"`
		Owner  string        `json:"owner"`
		Fields []RecordField `json:"fields"`
		Links  []RecordRef   `json:"links,omitempty"`
		In     []RecordIn    `json:"in"`
	}

	// RecordIn is the rows of Table whose Column references a record, newest first; Total counts all of them, Refs
	// the newest page.
	RecordIn struct {
		Table  string      `json:"table"`
		Column string      `json:"column"`
		Total  int         `json:"total"`
		Refs   []RecordRef `json:"refs"`
	}

	// RecordPage is a page of one RecordIn group and the group's Total.
	RecordPage struct {
		Refs  []RecordRef `json:"refs"`
		Total int         `json:"total"`
	}

	// RecordField is a column: Type is its declared type, or json; Ref the row it references.
	RecordField struct {
		Name  string         `json:"name"`
		Type  string         `json:"type"`
		Value jsontext.Value `json:"value"`
		Ref   *RecordRef     `json:"ref,omitempty"`
	}

	// RecordRef is a row of Table by its id; Column is the referencing column, or the referenced one on a Ref.
	RecordRef struct {
		Table  string `json:"table"`
		Column string `json:"column"`
		ID     string `json:"id"`
	}

	// TableInfo is a schema table with its owner feature (empty when none), row count and bytes on disk with its indexes.
	TableInfo struct {
		Table string `json:"table"`
		Owner string `json:"owner"`
		Rows  int64  `json:"rows"`
		Bytes int64  `json:"bytes"`
	}

	// TableRow is a row of a table by its key, with the rows its non-null reference columns point at.
	TableRow struct {
		ID   string      `json:"id"`
		Refs []RecordRef `json:"refs"`
	}

	// TablePage is a page of a table's rows, newest first, and the table's row Total.
	TablePage struct {
		Rows  []TableRow `json:"rows"`
		Total int        `json:"total"`
	}
)
