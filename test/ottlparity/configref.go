// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package ottlparity

import (
	"errors"
	"fmt"
	"reflect"
	"regexp"
	"slices"
	"strings"
)

var referenceRow = regexp.MustCompile("(?m)^\\| `([^`]+)` \\| ([^|]*?) \\|")

// ConfigSection returns the text under the "## Config" heading of a component's doc, up to the next
// "## " heading.
func ConfigSection(doc string) (string, error) {
	_, rest, ok := strings.Cut(doc, "## Config\n")
	if !ok {
		return "", errors.New(`the doc has no "## Config" heading`)
	}
	rest, _, _ = strings.Cut(rest, "\n## ")
	return rest, nil
}

// CheckConfigReference compares the "| `key` | default |" rows of the config section with def, the
// default config. A zero value is documented as "empty", a bool or a set value in backticks. Keys of a
// list of structs are written "list[].key".
func CheckConfigReference(doc string, def any) error {
	section, err := ConfigSection(doc)
	if err != nil {
		return err
	}
	want := map[string]string{}
	referenceKeys(reflect.ValueOf(def).Elem(), "", want)
	var errs []error
	seen := map[string]bool{}
	for _, row := range referenceRow.FindAllStringSubmatch(section, -1) {
		key, value := row[1], row[2]
		switch expected, ok := want[key]; {
		case !ok:
			errs = append(errs, fmt.Errorf("the reference documents %q, which the config lacks", key))
		case seen[key]:
			errs = append(errs, fmt.Errorf("the reference documents %q twice", key))
		case value != expected:
			errs = append(errs, fmt.Errorf("%q has default %q, the reference says %q", key, expected, value))
		}
		seen[key] = true
	}
	keys := make([]string, 0, len(want))
	for key := range want {
		keys = append(keys, key)
	}
	slices.Sort(keys)
	for _, key := range keys {
		if !seen[key] {
			errs = append(errs, fmt.Errorf("the reference lacks %q", key))
		}
	}
	return errors.Join(errs...)
}

func referenceKeys(v reflect.Value, prefix string, out map[string]string) {
	for i := 0; i < v.NumField(); i++ {
		name, _, _ := strings.Cut(v.Type().Field(i).Tag.Get("mapstructure"), ",")
		if name == "" || name == "-" {
			continue
		}
		field := v.Field(i)
		if field.Kind() == reflect.Pointer && !field.IsNil() {
			field = field.Elem()
		}
		value := "empty"
		if field.Kind() == reflect.Bool || !field.IsZero() {
			value = fmt.Sprintf("`%v`", field.Interface())
		}
		out[prefix+name] = value
		if field.Kind() == reflect.Slice && field.Type().Elem().Kind() == reflect.Struct {
			referenceKeys(reflect.New(field.Type().Elem()).Elem(), prefix+name+"[].", out)
		}
	}
}

// ConfigBlocks returns the yaml blocks of the config section in order.
func ConfigBlocks(doc string) ([]string, error) {
	section, err := ConfigSection(doc)
	if err != nil {
		return nil, err
	}
	var blocks []string
	for {
		_, rest, ok := strings.Cut(section, "```yaml\n")
		if !ok {
			return blocks, nil
		}
		block, after, closed := strings.Cut(rest, "```")
		if !closed {
			return nil, errors.New("a yaml block is not closed")
		}
		blocks, section = append(blocks, block), after
	}
}
