// Copyright 2026 V-Lad
// SPDX-License-Identifier: Apache-2.0

// Package lookup reads a table file named in a component's config. The file is a YAML list of rows, read
// once at start. The package runs no command and opens no network connection.
package lookup

import (
	"errors"
	"fmt"
	"os"
	"path"

	"go.yaml.in/yaml/v3"
)

// Table holds the rows of one table file in file order.
type Table[V any] struct {
	rows  []V
	keys  []string
	exact map[string]int
	glob  bool
}

// Load reads the table at p. key gives the key of a row. With glob set a key is a glob and Get returns
// the first row that matches; otherwise a key matches exactly. A missing file, a row with an empty key, a
// repeated key, a bad glob or a file that is not a list fails the load with the path or the row number. An
// empty file is a valid table with no rows.
func Load[V any](p string, key func(V) string, glob bool) (*Table[V], error) {
	raw, err := os.ReadFile(p)
	if err != nil {
		return nil, fmt.Errorf("lookup table %s: %w", p, err)
	}
	var rows []V
	if err := yaml.Unmarshal(raw, &rows); err != nil {
		return nil, fmt.Errorf("lookup table %s: want a list of rows: %w", p, err)
	}
	t := &Table[V]{rows: rows, keys: make([]string, len(rows)), exact: make(map[string]int, len(rows)), glob: glob}
	for i, r := range rows {
		k := key(r)
		if k == "" {
			return nil, fmt.Errorf("lookup table %s: row %d has an empty key", p, i+1)
		}
		if first, dup := t.exact[k]; dup {
			return nil, fmt.Errorf("lookup table %s: row %d repeats the key %q of row %d", p, i+1, k, first+1)
		}
		if glob {
			if _, err := path.Match(k, ""); errors.Is(err, path.ErrBadPattern) {
				return nil, fmt.Errorf("lookup table %s: row %d has a bad glob %q", p, i+1, k)
			}
		}
		t.keys[i] = k
		t.exact[k] = i
	}
	return t, nil
}

// Get returns the row for name. The match is case-sensitive.
func (t *Table[V]) Get(name string) (V, bool) {
	if !t.glob {
		if i, ok := t.exact[name]; ok {
			return t.rows[i], true
		}
		var zero V
		return zero, false
	}
	for i, k := range t.keys {
		if ok, _ := path.Match(k, name); ok {
			return t.rows[i], true
		}
	}
	var zero V
	return zero, false
}

// Len is the number of rows.
func (t *Table[V]) Len() int { return len(t.rows) }
