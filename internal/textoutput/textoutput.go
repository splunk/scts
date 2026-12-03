// Package textoutput implements marshalling to human-readable (text) format
// of single elements ([MarshalElement]) and tables (slices) of elements ([MarshalSlice]).
package textoutput

import (
	"fmt"
	"io"
	"iter"
	"reflect"
	"strings"
	"testing"
	"text/tabwriter"
	"time"
)

var TZ = time.Local // For deterministic timezone in tests.

func checkTZUse() {
	if !testing.Testing() && TZ != time.Local {
		panic("textoutput.TZ overridden outside of test")
	}
}

// MarshalElement writes a single struct value to out as a two-column, aligned
// key-value list, one field per line:
//
//	Field1     value1
//	Field2     value2
//	OtherField value3
//
// Only exported fields of T are included. Fields can be customized with the
// "text" struct tag: a name override replaces the field name in output, "-"
// skips the field entirely, and the "embed" flag inlines a nested struct's
// fields.
//
// Pointer fields that are nil are omitted.
//
// MarshalElement panics when:
// - T is not a struct
// - T or any descenant field field carries an unsupported kind (e.g. slice, map)
// - struct tag is malformed
// - T or any descenant field carries an struct without explicit embed flag
func MarshalElement[T any](out io.Writer, val T) error {
	assertValidTextOutputType[T]()

	tw := tabwriter.NewWriter(out, 1, 1, 1, ' ', tabwriter.StripEscape)

	// Print key value pairs.
	afterFirst := false
	for name, val := range fieldNameValues(reflect.ValueOf(&val).Elem()) {
		if val == nil {
			continue
		}

		if afterFirst {
			if _, err := tw.Write([]byte("\n")); err != nil {
				return err
			}
		}
		afterFirst = true

		if _, err := tw.Write([]byte{tabwriter.Escape}); err != nil {
			return err
		}
		if _, err := tw.Write([]byte(name)); err != nil {
			return err
		}
		if _, err := tw.Write([]byte{tabwriter.Escape}); err != nil {
			return err
		}

		if _, err := tw.Write([]byte("\t")); err != nil {
			return err
		}

		if _, err := tw.Write([]byte{tabwriter.Escape}); err != nil {
			return err
		}
		if _, err := tw.Write([]byte(*val)); err != nil {
			return err
		}
		if _, err := tw.Write([]byte{tabwriter.Escape}); err != nil {
			return err
		}
	}

	if _, err := tw.Write([]byte("\n")); err != nil {
		return err
	}

	if err := tw.Flush(); err != nil {
		return err
	}

	return nil
}

// MarshalSlice writes a slice of struct values to out as an aligned table.
// The first row contains column headers derived from field names; each
// subsequent row holds the values for one element:
//
//	Field1  Field2  Field3
//	val1    val2    val3
//	        val5    val6
//	val7            val9
//
// Refer to [MarshalElement] for the documentation of custom struct tags.
//
// Nil pointer fields are always rendered as an empty place.
// For nil structs, prints all fields of that struct as being empty.
//
// MarshalSlice panics under the same conditions as [MarshalElement].
func MarshalSlice[T any](out io.Writer, vals []T) error {
	assertValidTextOutputType[T]()

	tw := tabwriter.NewWriter(out, 1, 1, 1, ' ', tabwriter.StripEscape)

	// Print field names, table header.
	afterFirst := false
	for name := range fieldNames(reflect.TypeFor[T]()) {
		if afterFirst {
			if _, err := tw.Write([]byte("\t")); err != nil {
				return err
			}
		}
		afterFirst = true

		if _, err := tw.Write([]byte{tabwriter.Escape}); err != nil {
			return err
		}
		if _, err := tw.Write([]byte(name)); err != nil {
			return err
		}
		if _, err := tw.Write([]byte{tabwriter.Escape}); err != nil {
			return err
		}
	}

	// Print values.
	for _, elem := range vals {
		if _, err := tw.Write([]byte("\n")); err != nil {
			return err
		}

		afterFirst := false
		for _, val := range fieldNameValues(reflect.ValueOf(&elem).Elem()) {
			if afterFirst {
				if _, err := tw.Write([]byte("\t")); err != nil {
					return err
				}
			}
			afterFirst = true

			if val != nil {
				if _, err := tw.Write([]byte{tabwriter.Escape}); err != nil {
					return err
				}
				if _, err := tw.Write([]byte(*val)); err != nil {
					return err
				}
				if _, err := tw.Write([]byte{tabwriter.Escape}); err != nil {
					return err
				}
			} else {
				if _, err := tw.Write([]byte(" ")); err != nil {
					return err
				}
			}
		}
	}

	if _, err := tw.Write([]byte("\n")); err != nil {
		return err
	}

	if err := tw.Flush(); err != nil {
		return err
	}

	return nil
}

type textTag struct {
	Name   string
	Ignore bool
	Embed  bool
}

func parseTextTag(field reflect.StructField) (textTag, error) {
	strTag, ok := field.Tag.Lookup("text")
	if !ok {
		return textTag{Name: field.Name}, nil
	}

	name, flags, _ := strings.Cut(strTag, ",")
	if name == "-" {
		if flags != "" {
			return textTag{}, fmt.Errorf(`text flag specified ignore name ("-") with unexpected flags: %q`, flags)
		}
		return textTag{Name: "", Ignore: true}, nil
	}

	if name == "" {
		name = field.Name
	}

	tag := textTag{Name: name}

	if flags == "" {
		return tag, nil
	}

	for flag := range strings.SplitSeq(flags, ",") {
		switch flag {
		case "embed":
			tag.Embed = true
		default:
			return textTag{}, fmt.Errorf("unexpected flag: %q", flag)
		}
	}

	return tag, nil
}

func assertValidTextOutputType[T any]() {
	var check func(typ reflect.Type, fieldNames map[string]struct{})
	check = func(typ reflect.Type, fieldNames map[string]struct{}) {
		if typ.Kind() != reflect.Struct {
			panic(fmt.Sprintf("textoutput: %v is not a struct type", typ))
		}

		for _, field := range reflect.VisibleFields(typ) {
			if field.Anonymous || !field.IsExported() {
				continue
			}

			tag, err := parseTextTag(field)
			if err != nil {
				panic(fmt.Sprintf("textoutput: %v.%v contains malformed text tags: %v", typ, field.Name, err))
			}

			if tag.Ignore {
				continue
			}

			switch {
			case isSupportedType(field.Type):
				if _, ok := fieldNames[tag.Name]; ok {
					panic(fmt.Sprintf("textoutput: %v.%v duplicate field detected", typ, field.Name))
				}
				fieldNames[tag.Name] = struct{}{}
			case field.Type.Kind() == reflect.Struct,
				(field.Type.Kind() == reflect.Pointer && field.Type.Elem().Kind() == reflect.Struct):
				if !tag.Embed {
					panic(fmt.Sprintf("textoutput: %v.%v unexpected struct type %v", typ, field.Name, field.Type))
				}

				if field.Type.Kind() == reflect.Pointer {
					check(field.Type.Elem(), fieldNames)
				} else {
					check(field.Type, fieldNames)
				}
			default:
				panic(fmt.Sprintf("textoutput: %v.%v unsupported type %v", typ, field.Name, field.Type))
			}
		}
	}

	check(reflect.TypeFor[T](), make(map[string]struct{}))
}

func fieldNames(typ reflect.Type) iter.Seq[string] {
	var fieldNames func(typ reflect.Type, yield func(string) bool) bool
	fieldNames = func(typ reflect.Type, yield func(string) bool) bool {
		if typ.Kind() != reflect.Struct {
			panic("unreachable")
		}

		for _, field := range reflect.VisibleFields(typ) {
			if field.Anonymous || !field.IsExported() {
				continue
			}

			tag, err := parseTextTag(field)
			if err != nil {
				panic("unreachable")
			}

			if tag.Ignore {
				continue
			}

			switch {
			case isSupportedType(field.Type):
				if !yield(tag.Name) {
					return false
				}
			case field.Type.Kind() == reflect.Struct,
				(field.Type.Kind() == reflect.Pointer && field.Type.Elem().Kind() == reflect.Struct):
				if !tag.Embed {
					panic("unreachable")
				}

				fieldType := field.Type
				if fieldType.Kind() == reflect.Pointer {
					fieldType = fieldType.Elem()
				}

				if !fieldNames(fieldType, yield) {
					return false
				}
			default:
				panic("unreachable")
			}
		}

		return true
	}

	return func(yield func(string) bool) { fieldNames(typ, yield) }
}

func fieldNameValues(val reflect.Value) iter.Seq2[string, *string] {
	var fieldNameValues func(val reflect.Value, yield func(name string, value *string) bool) bool
	fieldNameValues = func(val reflect.Value, yield func(name string, value *string) bool) bool {
		if val.Type().Kind() != reflect.Struct {
			panic("unreachable")
		}

		for _, field := range reflect.VisibleFields(val.Type()) {
			if field.Anonymous || !field.IsExported() {
				continue
			}

			tag, err := parseTextTag(field)
			if err != nil {
				panic("unreachable")
			}

			if tag.Ignore {
				continue
			}

			fieldVal := val.FieldByIndex(field.Index)

			switch {
			case isSupportedType(field.Type):
				if !yield(tag.Name, printValue(fieldVal)) {
					return false
				}
			case field.Type.Kind() == reflect.Struct,
				(field.Type.Kind() == reflect.Pointer && field.Type.Elem().Kind() == reflect.Struct):
				if !tag.Embed {
					panic("unreachable")
				}

				if fieldVal.Kind() == reflect.Pointer {
					if fieldVal.IsNil() {
						for name := range fieldNames(field.Type.Elem()) {
							if !yield(name, nil) {
								return false
							}
						}
						continue
					}
					fieldVal = fieldVal.Elem() // dereference
				}

				if !fieldNameValues(fieldVal, yield) {
					return false
				}
			default:
				panic("unreachable")
			}
		}

		return true
	}

	return func(yield func(name string, value *string) bool) { fieldNameValues(val, yield) }
}

func isSupportedType(typ reflect.Type) bool {
	switch {
	case typ == reflect.TypeFor[time.Time](),
		typ.Implements(reflect.TypeFor[fmt.Stringer]()):
		return true
	}

	if typ.Kind() == reflect.Pointer {
		typ = typ.Elem() // unwrap pointer
	}

	switch typ.Kind() {
	case reflect.Bool, reflect.String,
		reflect.Int8, reflect.Int16,
		reflect.Int32, reflect.Int64,
		reflect.Uint8, reflect.Uint16,
		reflect.Uint32, reflect.Uint64,
		reflect.Int, reflect.Uint:
		return true
	}

	return false
}

func printValue(val reflect.Value) *string {
	if t, ok := reflect.TypeAssert[time.Time](val); ok {
		checkTZUse()
		return new(t.In(TZ).Format(time.DateTime))
	}

	if val.Kind() == reflect.Pointer && val.IsNil() {
		return nil
	}

	if stringer, ok := reflect.TypeAssert[fmt.Stringer](val); ok {
		return new(stringer.String())
	}

	if val.Kind() == reflect.Pointer {
		val = val.Elem() // dereference
	}

	switch val.Kind() {
	case reflect.Bool, reflect.String,
		reflect.Int8, reflect.Int16,
		reflect.Int32, reflect.Int64,
		reflect.Uint8, reflect.Uint16,
		reflect.Uint32, reflect.Uint64,
		reflect.Int, reflect.Uint:
		return new(fmt.Sprintf("%v", val.Interface()))
	default:
		panic("unreachable")
	}
}
